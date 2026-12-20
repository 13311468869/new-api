package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupLogExportControllerTest(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})

	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "log-export-http.db")
	service.ResetLogExportRateLimiter()
	require.NoError(t, model.InitDB())

	database := model.DB
	sqlDB, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = database
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, database.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}, &model.User{}, &model.Log{}))
	t.Cleanup(func() {
		// 每个用例都要求一个干净的「当前活动任务」，否则第二次入队会被去重。
		require.NoError(t, database.Where("type = ?", model.SystemTaskTypeLogExport).Delete(&model.SystemTask{}).Error)
	})
	return database
}

// newLogExportContext 构造一个已通过鉴权的 gin.Context，绕过中间件直接测 handler。
func newLogExportContext(method, target string, userId, role int) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, target, nil)
	c.Set("id", userId)
	c.Set("role", role)
	return c, recorder
}

func decodeApiBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := map[string]any{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	return body
}

func TestCreateLogExportTaskQueuesTask(t *testing.T) {
	database := setupLogExportControllerTest(t)
	root := &model.User{Username: "export-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, database.Create(root).Error)
	t.Setenv("LOG_EXPORT_DIR", t.TempDir())

	now := time.Now().Unix()
	c, recorder := newLogExportContext(http.MethodPost, "/api/log/export/task?start_timestamp="+
		formatInt(now-3600)+"&end_timestamp="+formatInt(now)+"&type=2", root.Id, common.RoleRootUser)
	CreateLogExportTask(c)
	require.Equal(t, http.StatusOK, recorder.Code)

	body := decodeApiBody(t, recorder)
	require.Equal(t, true, body["success"])
	data, ok := body["data"].(map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, data["task_id"])

	task, err := model.GetSystemTaskByTaskID(data["task_id"].(string))
	require.NoError(t, err)
	require.NotNil(t, task)
	require.Equal(t, model.SystemTaskTypeLogExport, task.Type)
	require.Equal(t, model.SystemTaskStatusPending, task.Status)

	payload := service.LogExportPayload{}
	require.NoError(t, task.DecodePayload(&payload))
	require.True(t, payload.All)
	require.Equal(t, root.Id, payload.UserId)
	require.Equal(t, model.LogTypeConsume, payload.Type)
}

func TestCreateLogExportTaskRejectsConcurrentExport(t *testing.T) {
	database := setupLogExportControllerTest(t)
	root := &model.User{Username: "export-root-2", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, database.Create(root).Error)
	t.Setenv("LOG_EXPORT_DIR", t.TempDir())

	now := time.Now().Unix()
	query := "?start_timestamp=" + formatInt(now-3600) + "&end_timestamp=" + formatInt(now)

	c1, recorder1 := newLogExportContext(http.MethodPost, "/api/log/export/task"+query, root.Id, common.RoleRootUser)
	CreateLogExportTask(c1)
	body1 := decodeApiBody(t, recorder1)
	firstId := body1["data"].(map[string]any)["task_id"].(string)

	c2, recorder2 := newLogExportContext(http.MethodPost, "/api/log/export/task"+query, root.Id, common.RoleRootUser)
	CreateLogExportTask(c2)
	body2 := decodeApiBody(t, recorder2)
	require.Equal(t, false, body2["success"])
	// 重复入队要把正在跑的那个任务带回去，前端才能接着轮询。
	require.Equal(t, firstId, body2["data"].(map[string]any)["task_id"])
}

func TestGetLogExportTaskRejectsUnknownTask(t *testing.T) {
	database := setupLogExportControllerTest(t)
	root := &model.User{Username: "export-root-3", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, database.Create(root).Error)

	c, recorder := newLogExportContext(http.MethodGet, "/api/log/export/task/not-a-task", root.Id, common.RoleRootUser)
	c.Params = gin.Params{{Key: "task_id", Value: "not-a-task"}}
	GetLogExportTask(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestDownloadLogExportTaskChecksKey(t *testing.T) {
	database := setupLogExportControllerTest(t)
	root := &model.User{Username: "export-root-4", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AffCode: "lexp4"}
	require.NoError(t, database.Create(root).Error)
	other := &model.User{Username: "export-user-4", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "lexp5"}
	require.NoError(t, database.Create(other).Error)

	dir := t.TempDir()
	t.Setenv("LOG_EXPORT_DIR", dir)
	task, err := model.CreateSystemTask(model.SystemTaskTypeLogExport, service.LogExportPayload{
		UserId: root.Id, Role: common.RoleRootUser, All: true, StartTimestamp: time.Now().Unix() - 3600,
	}, nil)
	require.NoError(t, err)
	require.NoError(t, database.Model(task).Update("status", model.SystemTaskStatusSucceeded).Error)

	const key = "k1234567890"
	require.NoError(t, database.Model(task).Updates(map[string]any{
		"result": `{"file_name":"x.csv","size":10,"rows":3,"download_key":"` + key + `","duration_ms":1}`,
	}).Error)
	path := service.LogExportFilePath(task.TaskID)
	require.NoError(t, os.WriteFile(path, []byte("a,b\n1,2\n"), 0o644))

	// 正确 key：返回文件。
	c, recorder := newLogExportContext(http.MethodGet, "/api/log/export/task/"+task.TaskID+"/download?key="+key, root.Id, common.RoleRootUser)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	DownloadLogExportTask(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), "a,b")

	// 错误 key：403。
	c2, recorder2 := newLogExportContext(http.MethodGet, "/api/log/export/task/"+task.TaskID+"/download?key=wrong", root.Id, common.RoleRootUser)
	c2.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	DownloadLogExportTask(c2)
	require.Equal(t, http.StatusForbidden, recorder2.Code)

	// 非发起人的普通用户：403（管理员可以看他人任务，但同样必须带对 key）。
	c3, recorder3 := newLogExportContext(http.MethodGet, "/api/log/export/task/"+task.TaskID+"/download?key="+key, other.Id, common.RoleCommonUser)
	c3.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	DownloadLogExportTask(c3)
	require.Equal(t, http.StatusForbidden, recorder3.Code)
}

func formatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}

// TestCreateLogExportTaskReturns429WhenBusy 验证别人占用导出名额时返回 429 和
// 明确原因，而不是把别人的 task_id 塞回给前端（前端轮询会 403）。
func TestCreateLogExportTaskReturns429WhenBusy(t *testing.T) {
	database := setupLogExportControllerTest(t)
	root := &model.User{Username: "export-owner", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AffCode: "OWNER001"}
	other := &model.User{Username: "export-other", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "OTHER002"}
	require.NoError(t, database.Create(root).Error)
	require.NoError(t, database.Create(other).Error)
	t.Setenv("LOG_EXPORT_DIR", t.TempDir())

	now := time.Now().Unix()
	query := "?start_timestamp=" + formatInt(now-3600) + "&end_timestamp=" + formatInt(now)

	c1, recorder1 := newLogExportContext(http.MethodPost, "/api/log/export/task"+query, root.Id, common.RoleRootUser)
	CreateLogExportTask(c1)
	require.Equal(t, http.StatusOK, recorder1.Code)

	c2, recorder2 := newLogExportContext(http.MethodPost, "/api/log/export/task"+query, other.Id, common.RoleCommonUser)
	CreateLogExportTask(c2)
	require.Equal(t, http.StatusTooManyRequests, recorder2.Code)
	body2 := decodeApiBody(t, recorder2)
	require.Equal(t, false, body2["success"])
	require.Contains(t, body2["message"], "另一个导出任务正在进行")
	require.Nil(t, body2["data"])
}
