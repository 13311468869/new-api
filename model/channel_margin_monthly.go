package model

import (
	"gorm.io/gorm"
)

// ChannelMarginMonthly 是按自然月预聚合的渠道毛利明细行。
//
// 粒度与运行时的聚合桶一致：渠道 × 模型 × 用户 × 日志记录的客户折扣 × 分组倍率。
// 只存「原始事实」（实收、官方原价、token、请求数），成本在查询时按当前进价配置计算，
// 这样管理员改了进价不用等下一次跑批，历史月份的成本口径也不会被冻死。
type ChannelMarginMonthly struct {
	Id               int64   `json:"id" gorm:"primaryKey"`
	Month            string  `json:"month" gorm:"type:varchar(7);index:idx_channel_margin_month,priority:1"`
	ChannelId        int     `json:"channel_id" gorm:"index:idx_channel_margin_month,priority:2"`
	ChannelName      string  `json:"channel_name" gorm:"type:varchar(255)"`
	UserId           int     `json:"user_id" gorm:"index:idx_channel_margin_month,priority:3"`
	Username         string  `json:"username" gorm:"type:varchar(255)"`
	ModelName        string  `json:"model_name" gorm:"type:varchar(128)"`
	DiscountRatio    float64 `json:"discount_ratio"`
	GroupRatio       float64 `json:"group_ratio"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	RevenueQuota     int64   `json:"revenue_quota"`
	ListQuota        float64 `json:"list_quota"`
	ComputedAt       int64   `json:"computed_at"`
}

func (ChannelMarginMonthly) TableName() string {
	return "channel_margin_monthly"
}

// 月度跑批状态，用于判断某个月是否已经算完、避免重复跑。
const (
	ChannelMarginMonthlyStatusRunning   = "running"
	ChannelMarginMonthlyStatusSucceeded = "succeeded"
	ChannelMarginMonthlyStatusFailed    = "failed"
)

type ChannelMarginMonthlyMeta struct {
	Month       string `json:"month" gorm:"type:varchar(7);primaryKey"`
	Status      string `json:"status" gorm:"type:varchar(16)"`
	GeneratedAt int64  `json:"generated_at"`
	RowCount    int64  `json:"row_count"`
	DurationMs  int64  `json:"duration_ms"`
	Message     string `json:"message" gorm:"type:text"`
}

func (ChannelMarginMonthlyMeta) TableName() string {
	return "channel_margin_monthly_meta"
}

func GetChannelMarginMonthlyMeta(month string) (*ChannelMarginMonthlyMeta, error) {
	if month == "" {
		return nil, nil
	}
	var meta ChannelMarginMonthlyMeta
	err := DB.Where("month = ?", month).First(&meta).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &meta, nil
}

func UpsertChannelMarginMonthlyMeta(meta *ChannelMarginMonthlyMeta) error {
	if meta == nil || meta.Month == "" {
		return nil
	}
	return DB.Save(meta).Error
}

// ListChannelMarginMonthlyMetas 返回最近几个月的跑批状态，供报表页做月份下拉。
func ListChannelMarginMonthlyMetas(limit int) ([]ChannelMarginMonthlyMeta, error) {
	if limit <= 0 {
		limit = 12
	}
	var metas []ChannelMarginMonthlyMeta
	err := DB.Order("month DESC").Limit(limit).Find(&metas).Error
	return metas, err
}

func GetChannelMarginMonthlyRows(month string) ([]ChannelMarginMonthly, error) {
	var rows []ChannelMarginMonthly
	if month == "" {
		return rows, nil
	}
	err := DB.Where("month = ?", month).Find(&rows).Error
	return rows, err
}

// ReplaceChannelMarginMonthlyRows 用一次跑批的结果整体替换某个月的明细。
// 先删后插放在一个事务里，避免报表读到半个月的中间态。
func ReplaceChannelMarginMonthlyRows(month string, rows []ChannelMarginMonthly) error {
	if month == "" {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("month = ?", month).Delete(&ChannelMarginMonthly{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.CreateInBatches(&rows, 500).Error
	})
}

// ClearChannelMarginMonthly 清掉某个月的明细（跑批重算前使用）。
func ClearChannelMarginMonthly(month string) error {
	if month == "" {
		return nil
	}
	return DB.Where("month = ?", month).Delete(&ChannelMarginMonthly{}).Error
}
