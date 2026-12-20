package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// runExportOnce 建任务、抢占并同步执行一次导出，返回收尾后的任务。
func runExportOnce(t *testing.T, payload LogExportPayload) *model.SystemTask {
	t.Helper()
	task, err := model.CreateSystemTask(model.SystemTaskTypeLogExport, payload, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, model.SystemTaskTypeLogExport, "test-runner", time.Now().Add(2*time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, ok)
	runLogExportTask(context.Background(), claimed, "test-runner")

	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("type = ?", model.SystemTaskTypeLogExport).Delete(&model.SystemTask{}).Error)
	})
	return finished
}

func exportTestPayload() LogExportPayload {
	return LogExportPayload{
		UserId:         1,
		Role:           common.RoleRootUser,
		All:            true,
		StartTimestamp: time.Now().Add(-48 * time.Hour).Unix(),
		EndTimestamp:   time.Now().Unix(),
	}
}

// TestLogExportRowLimit 验证硬上限：超一行就整单失败并清掉半成品文件，
// 不把上 GB 的文件和几分钟的数据库读压到生产上。
func TestLogExportRowLimit(t *testing.T) {
	database := setupLogExportTestDB(t)
	previousInterval := logExportStateInterval
	logExportStateInterval = time.Hour
	t.Cleanup(func() { logExportStateInterval = previousInterval })

	previousMax := logExportMaxRows
	logExportMaxRows = 3
	t.Cleanup(func() { logExportMaxRows = previousMax })

	dir := t.TempDir()
	t.Setenv("LOG_EXPORT_DIR", dir)
	seedLogs(t, database, 4)

	over := runExportOnce(t, exportTestPayload())
	require.Equal(t, model.SystemTaskStatusFailed, over.Status)
	require.Contains(t, over.Error, "100 万行")
	_, statErr := os.Stat(LogExportFilePath(over.TaskID))
	require.True(t, os.IsNotExist(statErr), "超限后必须删掉半成品文件")

	// 与上限相等则必须成功，避免客户正好 100 万行被误杀。
	logExportMaxRows = 3
	require.NoError(t, database.Where("type = ?", model.SystemTaskTypeLogExport).Delete(&model.SystemTask{}).Error)
	require.NoError(t, database.Exec("DELETE FROM logs").Error)
	seedLogs(t, database, 3)

	exact := runExportOnce(t, exportTestPayload())
	require.Equal(t, model.SystemTaskStatusSucceeded, exact.Status)
	result := LogExportResult{}
	require.NoError(t, exact.DecodeResult(&result))
	require.Equal(t, int64(3), result.Rows)
	require.Equal(t, int64(4), countLines(t, LogExportFilePath(exact.TaskID)))
}

// TestEnforceLogExportDirCap 验证目录总量上限：从最旧的文件开始删到达标，
// 让反复导出不会把磁盘写满。
func TestEnforceLogExportDirCap(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-3 * time.Hour)
	write := func(name string, size int, mtime time.Time) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o644))
		require.NoError(t, os.Chtimes(filepath.Join(dir, name), mtime, mtime))
	}
	write("old.csv", 1200, old)
	write("mid.csv", 1200, old.Add(time.Hour))
	write("new.csv", 600, old.Add(2*time.Hour))

	remaining := enforceLogExportDirCap(dir, 2000)
	require.LessOrEqual(t, remaining, int64(2000))
	_, err := os.Stat(filepath.Join(dir, "old.csv"))
	require.True(t, os.IsNotExist(err), "最旧的文件应先被清理")
	_, err = os.Stat(filepath.Join(dir, "mid.csv"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(dir, "new.csv"))
	require.NoError(t, err)
	require.Equal(t, int64(1800), remaining)
}

// TestReserveLogExportSlot 验证单用户频率限制：5 分钟冷却 + 每小时 3 次。
func TestReserveLogExportSlot(t *testing.T) {
	ResetLogExportRateLimiter()
	t.Cleanup(ResetLogExportRateLimiter)

	require.NoError(t, ReserveLogExportSlot(99))
	require.ErrorIs(t, ReserveLogExportSlot(99), ErrLogExportCooldown)

	// 模拟已经用完每小时额度、且过了冷却窗口的第二次请求。
	logExportRateMu.Lock()
	entry := logExportRates[99]
	entry.count = logExportHourlyLimit
	entry.lastAt = time.Now().Add(-10 * time.Minute)
	logExportRateMu.Unlock()
	require.ErrorIs(t, ReserveLogExportSlot(99), ErrLogExportHourlyLimit)

	// 0 表示匿名/后台调用，不做限制。
	require.NoError(t, ReserveLogExportSlot(0))
}

// TestEnqueueLogExportBusyForOtherUser 验证别人占着导出名额时返回 busy，
// 而不是把别人的 task_id 塞给前端。
func TestEnqueueLogExportBusyForOtherUser(t *testing.T) {
	setupLogExportTestDB(t)
	ResetLogExportRateLimiter()
	t.Cleanup(ResetLogExportRateLimiter)

	owner := exportTestPayload()
	owner.UserId = 1
	task, created, err := EnqueueLogExport(owner)
	require.NoError(t, err)
	require.True(t, created)

	// 同一用户重复提交：复用正在跑的任务，前端才能接着轮询。
	again, created, err := EnqueueLogExport(owner)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, task.TaskID, again.TaskID)

	other := exportTestPayload()
	other.UserId = 2
	_, _, err = EnqueueLogExport(other)
	require.True(t, errors.Is(err, ErrLogExportBusy))
}
