package controller

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// logExportTaskResponse 是一个导出任务对外暴露的全部信息。下载地址在任务
// 成功后才有值，且带一次性 key：浏览器原生下载无法附加 Authorization 头。
type logExportTaskResponse struct {
	TaskID      string `json:"task_id"`
	Status      string `json:"status"`
	Processed   int64  `json:"processed"`
	Total       int64  `json:"total"`
	Rows        int64  `json:"rows"`
	Size        int64  `json:"size"`
	Error       string `json:"error"`
	DownloadUrl string `json:"download_url"`
}

// CreateLogExportTask 入队一次「全部用户」的异步导出（管理员视图）。
func CreateLogExportTask(c *gin.Context) {
	createLogExportTask(c, true)
}

// CreateUserLogExportTask 入队一次「仅本人」的异步导出（用户视图）。
func CreateUserLogExportTask(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser && !operation_setting.GetLogSetting().UserExportEnabled {
		common.ApiErrorT(c, "Log export is disabled")
		return
	}
	createLogExportTask(c, false)
}

func createLogExportTask(c *gin.Context, all bool) {
	filter := logFilterFromQuery(c, all)
	startTimestamp, err := limitLogQueryRange(filter.StartTimestamp, filter.EndTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	payload := service.LogExportPayload{
		UserId:            c.GetInt("id"),
		Role:              c.GetInt("role"),
		All:               all,
		Type:              filter.Type,
		StartTimestamp:    startTimestamp,
		EndTimestamp:      filter.EndTimestamp,
		ModelName:         filter.ModelName,
		TokenName:         filter.TokenName,
		Channel:           filter.Channel,
		Group:             filter.Group,
		RequestId:         filter.RequestId,
		UpstreamRequestId: filter.UpstreamRequestId,
	}
	if all {
		payload.Username = filter.Username
	}

	task, created, err := service.EnqueueLogExport(payload)
	if err != nil {
		// 三件事都属于"稍后再来"：别人正在导出、间隔太短、每小时次数超限。
		// 返回 429 并给出明确原因，前端直接展示，不让客户误以为是系统坏了。
		if errors.Is(err, service.ErrLogExportBusy) ||
			errors.Is(err, service.ErrLogExportCooldown) ||
			errors.Is(err, service.ErrLogExportHourlyLimit) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		common.ApiError(c, err)
		return
	}
	if !created {
		// 同一时刻只允许一个导出在跑：DB 扫描和磁盘写入都要排队，这也顺手
		// 挡住了并发导出把小机器拖垮。前端据此提示「已有导出任务在跑」。
		c.JSON(200, gin.H{
			"success": false,
			"message": "Another log export is running. Try again after it finishes.",
			"data":    logExportTaskView(task),
		})
		return
	}
	common.ApiSuccess(c, logExportTaskView(task))
}

// GetLogExportTask 查询导出任务进度。只有任务发起人（或管理员）能查。
func GetLogExportTask(c *gin.Context) {
	task, ok := loadLogExportTask(c)
	if !ok {
		return
	}
	common.ApiSuccess(c, logExportTaskView(task))
}

// DownloadLogExportTask 直接返回生成的 CSV 文件。鉴权用任务结果里的
// 一次性 key，校验通过后用 http.ServeFile 落盘，浏览器流式接收不占内存。
func DownloadLogExportTask(c *gin.Context) {
	task, ok := loadLogExportTask(c)
	if !ok {
		return
	}
	if task.Status != model.SystemTaskStatusSucceeded {
		c.JSON(404, gin.H{"success": false, "message": "Export is not ready"})
		return
	}

	result := service.LogExportResult{}
	if err := task.DecodeResult(&result); err != nil || result.DownloadKey == "" {
		c.JSON(404, gin.H{"success": false, "message": "Export result is unavailable"})
		return
	}
	if c.Query("key") != result.DownloadKey {
		c.JSON(403, gin.H{"success": false, "message": "Invalid download key"})
		return
	}

	path := service.LogExportFilePath(task.TaskID)
	if filepath.Base(path) != task.TaskID+".csv" {
		c.JSON(404, gin.H{"success": false, "message": "Export file is unavailable"})
		return
	}
	if _, err := os.Stat(path); err != nil {
		c.JSON(404, gin.H{"success": false, "message": "Export file is unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.FileAttachment(path, "usage-logs-"+task.TaskID+".csv")
}

// loadLogExportTask 取任务并校验归属。查询不存在的任务统一返回 404，避免
// 让人试探 task_id。
func loadLogExportTask(c *gin.Context) (*model.SystemTask, bool) {
	taskID := c.Param("task_id")
	task, err := model.GetSystemTaskByTaskID(taskID)
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	if task == nil || task.Type != model.SystemTaskTypeLogExport {
		c.JSON(404, gin.H{"success": false, "message": "Export task not found"})
		return nil, false
	}
	payload := service.LogExportPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	if payload.UserId != c.GetInt("id") && c.GetInt("role") < common.RoleAdminUser {
		c.JSON(403, gin.H{"success": false, "message": "Forbidden"})
		return nil, false
	}
	return task, true
}

// logExportTaskView 把任务行拍平成前端需要的形状。
func logExportTaskView(task *model.SystemTask) logExportTaskResponse {
	view := logExportTaskResponse{
		TaskID: task.TaskID,
		Status: string(task.Status),
		Error:  task.Error,
	}
	state := service.LogExportState{}
	if err := task.DecodeState(&state); err == nil {
		view.Processed = state.Processed
		view.Total = state.Total
	}
	if task.Status == model.SystemTaskStatusSucceeded {
		result := service.LogExportResult{}
		if err := task.DecodeResult(&result); err == nil {
			view.Rows = result.Rows
			view.Size = result.Size
			view.DownloadUrl = "/api/log/export/task/" + task.TaskID + "/download?key=" + result.DownloadKey
		}
	}
	return view
}
