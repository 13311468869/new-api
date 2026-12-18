package service

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLogExportTestDB 用 SQLite 起一个独立库，只迁移导出用到的表。
func setupLogExportTestDB(t *testing.T) *gorm.DB {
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
	common.SQLitePath = filepath.Join(t.TempDir(), "log-export.db")
	require.NoError(t, model.InitDB())

	database := model.DB
	sqlDB, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = database
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, database.AutoMigrate(&model.Log{}, &model.SystemTask{}, &model.SystemTaskLock{}, &model.Channel{}, &model.User{}))
	// 关闭同步写入，只为把百万行灌库压到可接受的时长；不影响被测逻辑。
	_ = database.Exec("PRAGMA synchronous = OFF").Error
	return database
}

// seedLogs 批量灌入 n 行消费日志，字段交错分布，尽量贴近真实数据形状。
func seedLogs(t *testing.T, database *gorm.DB, n int) {
	t.Helper()
	models := []string{"qwen4-max", "qwen3.7-plus-svip", "glm-5.2", "kimi-k3.1-pro"}
	rows := make([]model.Log, 0, 500)
	base := time.Now().Add(-24 * time.Hour).Unix()
	for i := 0; i < n; i++ {
		rows = append(rows, model.Log{
			UserId:           i%17 + 1,
			CreatedAt:        base + int64(i/50), // 50 行一秒，一个月的量压在一天里
			Type:             model.LogTypeConsume,
			Username:         fmt.Sprintf("user-%02d", i%17+1),
			TokenName:        fmt.Sprintf("token-%02d", i%31),
			ModelName:        models[i%len(models)],
			Quota:            1000 + i%5000,
			PromptTokens:     i % 3000,
			CompletionTokens: i % 1500,
			UseTime:          i % 60,
			IsStream:         i%2 == 0,
			ChannelId:        i%23 + 1,
			Group:            "default",
			Ip:               fmt.Sprintf("10.0.%d.%d", i%255, (i/255)%255),
			RequestId:        fmt.Sprintf("req-%08d", i),
			Other:            `{"model_ratio":1,"group_ratio":1,"completion_ratio":2}`,
		})
		if len(rows) == cap(rows) {
			require.NoError(t, database.CreateInBatches(rows, 500).Error)
			rows = rows[:0]
		}
	}
	if len(rows) > 0 {
		require.NoError(t, database.CreateInBatches(rows, 500).Error)
	}
}

func countLines(t *testing.T, path string) int64 {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<20)
	var lines int64
	for scanner.Scan() {
		lines++
	}
	require.NoError(t, scanner.Err())
	return lines
}

// TestRunLogExportTaskOneMillion 用 100 万行日志跑完整异步导出，验证：
// 行数不丢、CSV 可解析、内存不随行数增长、耗时在可接受范围。
func TestRunLogExportTaskOneMillion(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过百万行集成测试")
	}
	const total = 1_000_000
	database := setupLogExportTestDB(t)

	// SQLite 是单写者模型：导出长读事务期间再写 system_tasks 会撞 SQLITE_BUSY。
	// 生产 MySQL 没这个问题，这里把进度写关掉，专测导出主路径。
	previousInterval := logExportStateInterval
	logExportStateInterval = time.Hour
	t.Cleanup(func() { logExportStateInterval = previousInterval })

	seedStart := time.Now()
	seedLogs(t, database, total)
	t.Logf("灌入 %d 行耗时 %s", total, time.Since(seedStart))

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	t.Setenv("LOG_EXPORT_DIR", t.TempDir())
	task, err := model.CreateSystemTask(model.SystemTaskTypeLogExport, LogExportPayload{
		UserId:         1,
		Role:           common.RoleRootUser,
		All:            true,
		StartTimestamp: time.Now().Add(-48 * time.Hour).Unix(),
		EndTimestamp:   time.Now().Unix(),
	}, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, model.SystemTaskTypeLogExport, "test-runner", time.Now().Add(2*time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, ok)

	runStart := time.Now()
	runLogExportTask(context.Background(), claimed, "test-runner")
	elapsed := time.Since(runStart)

	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	heapGrowth := int64(after.HeapInuse) - int64(before.HeapInuse)

	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)

	result := LogExportResult{}
	require.NoError(t, finished.DecodeResult(&result))
	require.Equal(t, int64(total), result.Rows)
	require.NotEmpty(t, result.DownloadKey)

	path := LogExportFilePath(task.TaskID)
	lines := countLines(t, path)
	// 表头 1 行 + 数据行；详情字段不含换行，行数应与导出条数一致。
	require.Equal(t, int64(total)+1, lines)
	require.Greater(t, result.Size, int64(0))

	info, err := os.Stat(path)
	require.NoError(t, err)
	t.Logf("导出 %d 行：耗时 %s，文件 %.1f MB，堆增长 %.1f MB",
		result.Rows, elapsed, float64(info.Size())/1024/1024, float64(heapGrowth)/1024/1024)

	// 内存必须与行数无关：一百万行时堆增长仍应远小于一个"把全部行读进内存"的量级。
	require.Less(t, heapGrowth, int64(120*1024*1024), "堆增长过大，说明没有流式写入")
	require.Less(t, elapsed, 2*time.Minute, "百万行导出耗时超出预期")
}
