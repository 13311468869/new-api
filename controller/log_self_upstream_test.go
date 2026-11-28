package controller

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// /api/log/self 必须按角色决定是否下发上游请求 ID：管理员可见，普通用户不可见。
func TestGetUserLogsHidesUpstreamRequestIdFromNonAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster })

	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	// SQLite 文件句柄必须在临时目录清理前关闭，否则 Windows 上会因文件被占用而报错。
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.Log{
		UserId: 1, Username: "alice", CreatedAt: now - 60,
		Type: model.LogTypeConsume, ModelName: "test-model", RequestId: "req-1",
		UpstreamRequestId: "upstream-secret-id",
	}).Error)

	firstItem := func(role int) map[string]any {
		t.Helper()
		resp := callLogHandler(t, GetUserLogs, 1, role, "p=1&page_size=10")
		require.Len(t, resp, 1)
		require.True(t, resp[0]["success"].(bool), "log list must succeed")
		items := resp[0]["data"].(map[string]any)["items"].([]any)
		require.NotEmpty(t, items)
		return items[0].(map[string]any)
	}

	userItem := firstItem(common.RoleCommonUser)
	_, visible := userItem["upstream_request_id"]
	assert.False(t, visible, "普通用户不应在日志响应里看到 upstream_request_id")

	adminItem := firstItem(common.RoleAdminUser)
	assert.Equal(t, "upstream-secret-id", adminItem["upstream_request_id"], "管理员应看到上游请求 ID")
}
