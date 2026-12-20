package service

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

const (
	// logExportFileRetention 是导出文件在磁盘上的保留时长。导出完成后用户
	// 通常几分钟内就会下载，一天足够，过期文件在每次跑批前顺手清理。
	logExportFileRetention = 24 * time.Hour
	// logExportWriteBuffer 是 CSV 写入缓冲区大小。
	logExportWriteBuffer = 1 << 22

	// logExportPauseEvery / logExportPause 给导出限速：每写 2000 行让出
	// 20ms，峰值压到约 10 万行/秒，避免和在线请求抢 MySQL 与 CPU。
	logExportPauseEvery = 2000
	logExportPause      = 20 * time.Millisecond
	// logExportMaxDuration 是单个导出任务的最长运行时间，超时即中止，
	// 防止坏任务长期占住全局唯一的导出名额。
	logExportMaxDuration = 30 * time.Minute
	// logExportDirMaxBytes 是导出目录的总量上限（2GB）。超过时先删最旧的
	// 文件；磁盘写满是唯一能把整站拖崩的方式，这里必须留硬边界。
	logExportDirMaxBytes int64 = 2 << 30
	// logExportCooldown 与 logExportHourlyLimit 限制单个用户的导出频率。
	logExportCooldown    = 5 * time.Minute
	logExportHourlyLimit = 3
)

// logExportRowLimitMessage 是超过行数上限时给客户看的说明。
const logExportRowLimitMessage = "单次导出最多 100 万行，请缩小时间范围或增加筛选条件后重试"

var (
	// logExportMaxRows 是单次导出的硬上限。ai 节点一天几万条日志，放开到
	// 全年会把文件写到上 GB、跑十几分钟；宁可让客户缩小范围，也不让一次
	// 导出吃掉整台机器的磁盘和数据库带宽。用变量而非常量，便于单测调小验证。
	logExportMaxRows int64 = 1_000_000
	// errLogExportRowLimit 是内部哨兵：命中行数上限时中止导出并给出可读提示。
	errLogExportRowLimit = errors.New("log export row limit exceeded")
	// ErrLogExportBusy 表示全局唯一的导出名额正被另一个用户占用。
	ErrLogExportBusy = errors.New("另一个导出任务正在进行，请等它结束后再试")
	// ErrLogExportCooldown 表示同一用户两次导出间隔不足。
	ErrLogExportCooldown = errors.New("两次导出之间至少间隔 5 分钟，请稍后再试")
	// ErrLogExportHourlyLimit 表示同一用户一小时内导出次数超限。
	ErrLogExportHourlyLimit = errors.New("每小时最多导出 3 次，请稍后再试")
)

// logExportStateInterval 控制进度写库的频率。导出可能有几百万行，按行写库
// 会把 system_tasks 打成热点，所以按时间节流。声明为变量是为了让集成测试
// 能关掉写库（SQLite 单写者模型下长读事务会与之互斥）。
var logExportStateInterval = 2 * time.Second

// LogExportPayload 是一次异步日志导出的全部条件。它把「谁导出、导出谁的、
// 导出哪些行」都固化到任务里，这样跑批时不受请求生命周期影响。
type LogExportPayload struct {
	UserId         int    `json:"user_id"`
	Role           int    `json:"role"`
	All            bool   `json:"all"`
	Type           int    `json:"type,omitempty"`
	StartTimestamp int64  `json:"start_timestamp"`
	EndTimestamp   int64  `json:"end_timestamp"`
	ModelName      string `json:"model_name,omitempty"`
	Username       string `json:"username,omitempty"`
	TokenName      string `json:"token_name,omitempty"`
	Channel        int    `json:"channel,omitempty"`
	Group          string `json:"group,omitempty"`
	RequestId      string `json:"request_id,omitempty"`
	// UpstreamRequestId 只有管理员视图会用到，普通用户导出时留空。
	UpstreamRequestId string `json:"upstream_request_id,omitempty"`
}

func (p LogExportPayload) filter() model.LogFilter {
	return model.LogFilter{
		Type:              p.Type,
		StartTimestamp:    p.StartTimestamp,
		EndTimestamp:      p.EndTimestamp,
		ModelName:         p.ModelName,
		Username:          p.Username,
		TokenName:         p.TokenName,
		Channel:           p.Channel,
		Group:             p.Group,
		RequestId:         p.RequestId,
		UpstreamRequestId: p.UpstreamRequestId,
	}
}

// LogExportState 是导出进度。Total 恒为 0：导出前先 count 一遍会把全表再扫
// 一次，代价比进度条本身大得多，前端按 Processed 显示「已导出 N 行」即可。
type LogExportState struct {
	Processed int64 `json:"processed"`
	Progress  int   `json:"progress"`
	Total     int64 `json:"total"`
}

// LogExportResult 是导出成功后的产物描述。DownloadKey 是一次性下载凭证：
// 下载走浏览器原生下载，无法带 Authorization 头，所以用随机 key 替代。
type LogExportResult struct {
	FileName    string `json:"file_name"`
	Size        int64  `json:"size"`
	Rows        int64  `json:"rows"`
	DownloadKey string `json:"download_key"`
	DurationMs  int64  `json:"duration_ms"`
}

// logExportHandler 把异步日志导出挂进 system task 框架，复用它的 DB 租约、
// 去重和状态机。
type logExportHandler struct{}

func (logExportHandler) Type() string { return model.SystemTaskTypeLogExport }

func (logExportHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	runLogExportTask(ctx, task, runnerID)
}

func init() {
	RegisterSystemTaskHandler(logExportHandler{})
}

// EnqueueLogExport 入队一次导出，并在同一处兜住三件事：
//  1. 全局唯一：已有导出在跑时，同一用户复用该任务（前端继续轮询），
//     其他用户直接得到 ErrLogExportBusy，不能借别人的任务号空转；
//  2. 频率限制：同用户 5 分钟内不能重复发起，每小时最多 3 次；
//  3. 与入队并行时的竞争：EnqueueSystemTask 返回的若是别人的任务，同样报忙。
func EnqueueLogExport(payload LogExportPayload) (*model.SystemTask, bool, error) {
	active, err := model.GetActiveSystemTask(model.SystemTaskTypeLogExport)
	if err != nil {
		return nil, false, err
	}
	if active != nil {
		activePayload := LogExportPayload{}
		if active.DecodePayload(&activePayload) == nil && activePayload.UserId == payload.UserId {
			return active, false, nil
		}
		return nil, false, ErrLogExportBusy
	}

	if err := ReserveLogExportSlot(payload.UserId); err != nil {
		return nil, false, err
	}

	task, created, err := EnqueueSystemTask(model.SystemTaskTypeLogExport, payload)
	if err != nil {
		return nil, false, err
	}
	if !created && task != nil {
		activePayload := LogExportPayload{}
		if task.DecodePayload(&activePayload) == nil && activePayload.UserId != payload.UserId {
			return nil, false, ErrLogExportBusy
		}
	}
	return task, created, nil
}

// LogExportDir 返回导出文件的落盘目录。优先用 data 卷（容器里挂载为
// /data），本地开发或没有该目录时退回进程目录下的 exports。
func LogExportDir() string {
	if dir := os.Getenv("LOG_EXPORT_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	for _, candidate := range []string{"/data/exports", "exports"} {
		if err := os.MkdirAll(candidate, 0o755); err == nil {
			return candidate
		}
	}
	return filepath.Join(os.TempDir(), "new-api-exports")
}

// LogExportFilePath 是某个任务对应的 CSV 路径。
func LogExportFilePath(taskID string) string {
	return filepath.Join(LogExportDir(), taskID+".csv")
}

// logExportHeader 与页面上的日志表列一致，费用按美元保留 6 位，详情保留
// 原始（已按角色去敏的）JSON。
var logExportHeader = []string{
	"时间", "类型", "用户", "令牌", "分组", "模型", "渠道", "流",
	"输入Tokens", "输出Tokens", "费用", "耗时秒", "IP", "请求ID", "详情",
}

func logExportTypeLabel(t int) string {
	switch t {
	case model.LogTypeTopup:
		return "充值"
	case model.LogTypeConsume:
		return "消费"
	case model.LogTypeManage:
		return "管理"
	case model.LogTypeSystem:
		return "系统"
	case model.LogTypeError:
		return "错误"
	case model.LogTypeRefund:
		return "退款"
	case model.LogTypeLogin:
		return "登录"
	default:
		return "未知"
	}
}

func logExportChannel(log *model.Log) string {
	if log.ChannelId == 0 {
		return ""
	}
	if log.ChannelName != "" {
		return fmt.Sprintf("#%d %s", log.ChannelId, log.ChannelName)
	}
	return fmt.Sprintf("#%d", log.ChannelId)
}

// logExportRow 把一行日志转成 CSV 记录。纯函数，便于单测。
func logExportRow(log *model.Log) []string {
	return []string{
		time.Unix(log.CreatedAt, 0).Format("2006-01-02 15:04:05"),
		logExportTypeLabel(log.Type),
		log.Username,
		log.TokenName,
		log.Group,
		log.ModelName,
		logExportChannel(log),
		strconv.FormatBool(log.IsStream),
		strconv.Itoa(log.PromptTokens),
		strconv.Itoa(log.CompletionTokens),
		formatLogExportQuota(log.Quota),
		strconv.Itoa(log.UseTime),
		log.Ip,
		log.RequestId,
		log.Other,
	}
}

func formatLogExportQuota(quota int) string {
	return strconv.FormatFloat(float64(quota)/common.QuotaPerUnit, 'f', 6, 64)
}

// pruneLogExportFiles 删除超过保留期的导出文件。失败的删除不阻断本次跑批。
func pruneLogExportFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-logExportFileRetention)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".csv" {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

type logExportFileInfo struct {
	path    string
	size    int64
	modTime time.Time
}

// enforceLogExportDirCap 把导出目录的总量压到上限内：超限时从最旧的文件开始
// 删。导出文件都是可再生成的临时产物，宁可早删，也不能让磁盘写满。
func enforceLogExportDirCap(dir string, capBytes int64) int64 {
	if capBytes <= 0 {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	files := make([]logExportFileInfo, 0, len(entries))
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".csv" {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		files = append(files, logExportFileInfo{
			path:    filepath.Join(dir, entry.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, file := range files {
		if total <= capBytes {
			break
		}
		if removeErr := os.Remove(file.path); removeErr == nil {
			total -= file.size
		}
	}
	return total
}

// logExportSleep 让导出主动放慢节奏，同时保持可取消。
func logExportSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func runLogExportTask(parent context.Context, task *model.SystemTask, runnerID string) {
	payload := LogExportPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}

	// 单个导出最长跑 30 分钟：坏任务不能长期占住全局唯一的导出名额。
	ctx, cancel := context.WithTimeout(parent, logExportMaxDuration)
	defer cancel()

	dir := LogExportDir()
	pruneLogExportFiles(dir)
	if remaining := enforceLogExportDirCap(dir, logExportDirMaxBytes); remaining >= logExportDirMaxBytes {
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil,
			errors.New("导出目录空间已满，请稍后重试（系统会自动清理超过 24 小时的导出文件）"))
		return
	}
	path := LogExportFilePath(task.TaskID)

	file, err := os.Create(path)
	if err != nil {
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}

	buffered := bufio.NewWriterSize(file, logExportWriteBuffer)
	writer := csv.NewWriter(buffered)
	startedAt := time.Now()
	rows := int64(0)
	var writeErr error

	if err := writer.Write(logExportHeader); err != nil {
		writeErr = err
	}

	lastStateAt := time.Now()
	reportState := func(force bool) {
		if !force && time.Since(lastStateAt) < logExportStateInterval {
			return
		}
		lastStateAt = time.Now()
		state := LogExportState{
			Processed: rows,
			Progress:  0,
			Total:     0,
		}
		_ = model.UpdateSystemTaskState(task.TaskID, runnerID, state)
	}

	onLog := func(log *model.Log) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err := writer.Write(logExportRow(log)); err != nil {
			return err
		}
		rows++
		if rows > logExportMaxRows {
			return errLogExportRowLimit
		}
		reportState(false)
		// 每 2000 行让出 20ms，把导出压成后台低优先级任务：慢一点没关系，
		// 不能把在线请求的数据库连接和 CPU 抢光。
		if rows%logExportPauseEvery == 0 {
			if err := logExportSleep(ctx, logExportPause); err != nil {
				return err
			}
		}
		return nil
	}

	if writeErr == nil {
		if payload.All {
			writeErr = model.StreamAllLogs(ctx, payload.filter(), payload.Role, onLog)
		} else {
			writeErr = model.StreamUserLogs(ctx, payload.UserId, payload.filter(), onLog)
		}
	}

	writer.Flush()
	if writeErr == nil {
		writeErr = writer.Error()
	}
	if writeErr == nil {
		writeErr = buffered.Flush()
	}

	var size int64
	if info, statErr := file.Stat(); statErr == nil {
		size = info.Size()
	}
	closeErr := file.Close()

	if ctx.Err() != nil {
		// 任务被取消（容器重启、租约丢失）或超时：清掉半成品，不留脏文件。
		_ = os.Remove(path)
		reason := ctx.Err()
		if errors.Is(reason, context.DeadlineExceeded) {
			reason = errors.New("导出超过 30 分钟仍未完成，已中止，请缩小时间范围或增加筛选条件后重试")
		}
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil, reason)
		return
	}
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		if errors.Is(writeErr, errLogExportRowLimit) {
			writeErr = errors.New(logExportRowLimitMessage)
		}
		_ = os.Remove(path)
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil, writeErr)
		return
	}

	downloadKey, err := common.GenerateRandomCharsKey(32)
	if err != nil {
		_ = os.Remove(path)
		logSystemTaskFinish(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}

	result := LogExportResult{
		FileName:    task.TaskID + ".csv",
		Size:        size,
		Rows:        rows,
		DownloadKey: downloadKey,
		DurationMs:  time.Since(startedAt).Milliseconds(),
	}
	logSystemTaskFinish(task, runnerID, model.SystemTaskStatusSucceeded, result, nil)
}

// logSystemTaskFinish 统一收尾，避免每个失败分支重复拼接错误信息。
func logSystemTaskFinish(task *model.SystemTask, runnerID string, status model.SystemTaskStatus, result any, runErr error) {
	message := ""
	if runErr != nil {
		message = runErr.Error()
		if !errors.Is(runErr, context.Canceled) {
			logger.LogWarn(context.Background(), common.LogText("log export task %s failed: %v", task.TaskID, message))
		}
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, status, result, message); err != nil {
		logger.LogWarn(context.Background(), common.LogText("system task %s failed to persist result: %v", task.TaskID, err))
	}
}
