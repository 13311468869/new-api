package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 使用日志的模型名/用户名/令牌名默认按「包含」模糊匹配，任务日志支持任务 ID 与用户名模糊搜索。
func TestLogAndTaskSearchAreFuzzy(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	previousDB, previousLog := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLog
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(&Log{}, &Task{}, &User{}))
	require.NoError(t, db.Exec("CREATE TABLE channels (id integer, name varchar(191))").Error)
	require.NoError(t, db.Exec("INSERT INTO channels (id, name) VALUES (18, 'ai-渠道_dream'), (1, 'ai-渠道')").Error)

	require.NoError(t, db.Create(&[]User{
		{Id: 1, Username: "alice_wang", AffCode: "aff001"},
		{Id: 2, Username: "bob_li", AffCode: "aff002"},
	}).Error)
	require.NoError(t, db.Create(&[]Log{
		{ChannelId: 18, ModelName: "doubao-seedream-5-5-261026", Username: "alice_wang", TokenName: "元泉App", Type: LogTypeConsume, CreatedAt: 100, Quota: 10},
		{ChannelId: 1, ModelName: "kimi-k3.1-pro-highspeed", Username: "bob_li", TokenName: "test", Type: LogTypeConsume, CreatedAt: 200, Quota: 20},
	}).Error)
	require.NoError(t, db.Create(&[]Task{
		{TaskID: "task_QkaRQnQR1POX", UserId: 1, Status: TaskStatusSuccess, SubmitTime: 100},
		{TaskID: "task_zzzzzzzz9999", UserId: 2, Status: TaskStatusSuccess, SubmitTime: 200},
	}).Error)

	// 模型名只输入中间一段也要能搜到。
	_, total, err := GetAllLogs(LogFilter{ModelName: "seedream"}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)

	// 用户名、令牌名同样模糊匹配。
	_, total, err = GetAllLogs(LogFilter{Username: "alice"}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	_, total, err = GetAllLogs(LogFilter{TokenName: "泉"}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)

	// 任务 ID 支持片段搜索，计数与列表口径一致。
	tasks := TaskGetAllTasks(0, 10, SyncTaskQueryParams{TaskID: "RQnQR"})
	require.Len(t, tasks, 1)
	require.Equal(t, int64(1), TaskCountAllTasks(SyncTaskQueryParams{TaskID: "RQnQR"}))

	// 按用户名模糊搜任务，走 users 子查询。
	tasks = TaskGetAllTasks(0, 10, SyncTaskQueryParams{Username: "alice"})
	require.Len(t, tasks, 1)
	require.Equal(t, "task_QkaRQnQR1POX", tasks[0].TaskID)
	require.Equal(t, int64(1), TaskCountAllTasks(SyncTaskQueryParams{Username: "alice"}))

	// 用户名与任务 ID 可以叠加。
	require.Empty(t, TaskGetAllTasks(0, 10, SyncTaskQueryParams{TaskID: "RQnQR", Username: "bob"}))
}

// 单字符搜索确实会被模糊匹配规则拒绝，前端提示文案依赖这个错误。
func TestFuzzySearchRejectsSingleCharacter(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB, previousLog := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLog
		_ = sqlDB.Close()
	})
	require.NoError(t, db.AutoMigrate(&Log{}))
	_, _, err = GetAllLogs(LogFilter{ModelName: "k"}, 0, 10)
	require.Error(t, err)
	require.Contains(t, err.Error(), "at least 2 characters")
}
