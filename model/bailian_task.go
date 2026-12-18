package model

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BailianTaskLog 是官方 Key 的任务级日志（来自 DashScope 任务查询接口）。
type BailianTaskLog struct {
	TaskId     string `json:"task_id" gorm:"primaryKey;size:128"`
	RequestId  string `json:"request_id" gorm:"size:128;index"`
	KeyId      string `json:"key_id" gorm:"size:64;index"`
	Model      string `json:"model" gorm:"size:128"`
	TaskType   string `json:"task_type" gorm:"size:64"`
	Status     string `json:"status" gorm:"size:32;index"`
	SubmitTime string `json:"submit_time" gorm:"size:32"`
	EndTime    string `json:"end_time" gorm:"size:32"`
	UsageRaw   string `json:"-" gorm:"type:text"`
	CreatedAt  int64  `json:"created_at" gorm:"index"`
	UpdatedAt  int64  `json:"updated_at"`
}

func (BailianTaskLog) TableName() string {
	return "bailian_task_logs"
}

// BailianTaskUsage 是 usage_raw 里保存的任务消耗明细。
type BailianTaskUsage struct {
	CollectedAt   string   `json:"collected_at,omitempty"`
	Model         string   `json:"model,omitempty"`
	TaskType      string   `json:"task_type,omitempty"`
	Resolution    string   `json:"resolution,omitempty"`
	AspectRatio   string   `json:"aspect_ratio,omitempty"`
	Fps           *float64 `json:"fps,omitempty"`
	InputSeconds  *float64 `json:"input_seconds,omitempty"`
	OutputSeconds *float64 `json:"output_seconds,omitempty"`
	Amount        *float64 `json:"amount,omitempty"`
	Original      *float64 `json:"original,omitempty"`
	CustomerPrice *float64 `json:"customer_price,omitempty"`
	Discount      float64  `json:"discount,omitempty"`
}

// ParseBailianTaskUsage 解析 usage_raw，失败时返回只带采集时间的空结构。
func ParseBailianTaskUsage(raw string) BailianTaskUsage {
	usage := BailianTaskUsage{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return usage
	}
	var fields map[string]any
	if err := common.UnmarshalJsonStr(raw, &fields); err != nil {
		return usage
	}
	usage.CollectedAt = usageString(fields, "collected_at")
	usage.Model = usageString(fields, "model")
	usage.TaskType = usageString(fields, "task_type")
	usage.Resolution = usageString(fields, "resolution")
	usage.AspectRatio = usageString(fields, "aspect_ratio")
	usage.Fps = usageFloatPtr(fields, "fps")
	usage.InputSeconds = usageFloatPtr(fields, "input_seconds")
	usage.OutputSeconds = usageFloatPtr(fields, "output_seconds")
	usage.Amount = usageFloatPtr(fields, "amount")
	usage.Original = usageFloatPtr(fields, "original")
	usage.CustomerPrice = usageFloatPtr(fields, "customer_price")
	usage.Discount = usageFloat(fields, "discount")
	return usage
}

func usageString(fields map[string]any, key string) string {
	if v, ok := fields[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func usageFloat(fields map[string]any, key string) float64 {
	switch v := fields[key].(type) {
	case float64:
		return v
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

func usageFloatPtr(fields map[string]any, key string) *float64 {
	if _, ok := fields[key]; !ok {
		return nil
	}
	value := usageFloat(fields, key)
	return &value
}

// BailianTaskFilter 描述一次任务日志查询。
type BailianTaskFilter struct {
	KeyId    string
	Status   string
	Search   string
	Page     int
	PageSize int
}

// BailianTaskPage 是分页后的任务日志结果。
type BailianTaskPage struct {
	Total int64            `json:"total"`
	Items []BailianTaskLog `json:"items"`
}

// ListBailianTaskLogs 分页查询任务日志。
func ListBailianTaskLogs(filter BailianTaskFilter) (*BailianTaskPage, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PageSize <= 0 {
		filter.PageSize = 30
	}
	if filter.PageSize > 200 {
		filter.PageSize = 200
	}
	query := DB.Model(&BailianTaskLog{})
	if keyId := strings.TrimSpace(filter.KeyId); keyId != "" {
		query = query.Where("key_id = ?", keyId)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("status = ?", strings.ToUpper(status))
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		query = query.Where(
			"task_id LIKE ? OR request_id LIKE ? OR model LIKE ?",
			"%"+search+"%", "%"+search+"%", "%"+search+"%",
		)
	}
	page := &BailianTaskPage{Items: make([]BailianTaskLog, 0)}
	if err := query.Count(&page.Total).Error; err != nil {
		return nil, err
	}
	err := query.
		Order("submit_time DESC").
		Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).
		Find(&page.Items).Error
	if err != nil {
		return nil, err
	}
	return page, nil
}

// UpsertBailianTaskLog 写入一条任务日志；已有记录时只在用量为空的情况下回填明细。
func UpsertBailianTaskLog(task *BailianTaskLog) error {
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "task_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status":     gorm.Expr("VALUES(status)"),
			"end_time":   gorm.Expr("IF(VALUES(end_time) <> '', VALUES(end_time), end_time)"),
			"usage_raw":  gorm.Expr("IF(VALUES(usage_raw) NOT IN ('', '{}') AND usage_raw NOT LIKE '%bailian_report%', VALUES(usage_raw), usage_raw)"),
			"updated_at": gorm.Expr("VALUES(updated_at)"),
		}),
	}).Create(task).Error
}

// GetBailianTasksSince 读取某个时间点之后的任务日志，供上层按 Key 聚合金额。
func GetBailianTasksSince(since int64, limit int) ([]BailianTaskLog, error) {
	if limit <= 0 || limit > 200000 {
		limit = 200000
	}
	tasks := make([]BailianTaskLog, 0, 512)
	err := DB.Where("created_at >= ?", since).Order("created_at desc").Limit(limit).Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}
