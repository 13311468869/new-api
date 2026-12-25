package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// ChannelMarginMonthly 是按自然月预聚合的渠道毛利明细行。
//
// 粒度与运行时的聚合桶一致：渠道 × 模型 × 用户 × 日志记录的客户折扣 × 分组倍率。
// 只存「原始事实」（实收、官方原价、token、请求数），成本在查询时按该行
// price_window_start 对应的进价历史版本计算；同价重复保存不会制造新行。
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

	// 跑批窗口只用于写入数据库里的 segment_* 三列，不属于 ChannelMarginMonthly 的常规列；
	// 用 gorm:"-" 避免 AutoMigrate 按 Go 类型去改线上可能已是 DATETIME 的列。
	SegmentStartUnix     int64 `json:"-" gorm:"-"`
	SegmentEndUnix       int64 `json:"-" gorm:"-"`
	PriceWindowStartUnix int64 `json:"-" gorm:"-"`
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
//
// 库里带时间段三列时（ai 版跑批的表结构），这里按「整月一个价格窗口」补上，
// 保证重算之后时间段列不会变空；没有这三列的库照旧写入。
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
		payload := monthlyRowsPayload(month, rows)
		return tx.Table(marginSegmentTableName).CreateInBatches(payload, 500).Error
	})
}

// monthlyRowBase 是 channel_margin_monthly 的公共列。
type monthlyRowBase struct {
	Month            string  `gorm:"column:month"`
	ChannelId        int     `gorm:"column:channel_id"`
	ChannelName      string  `gorm:"column:channel_name"`
	UserId           int     `gorm:"column:user_id"`
	Username         string  `gorm:"column:username"`
	ModelName        string  `gorm:"column:model_name"`
	DiscountRatio    float64 `gorm:"column:discount_ratio"`
	GroupRatio       float64 `gorm:"column:group_ratio"`
	Requests         int64   `gorm:"column:requests"`
	PromptTokens     int64   `gorm:"column:prompt_tokens"`
	CompletionTokens int64   `gorm:"column:completion_tokens"`
	RevenueQuota     int64   `gorm:"column:revenue_quota"`
	ListQuota        float64 `gorm:"column:list_quota"`
	ComputedAt       int64   `gorm:"column:computed_at"`
}

type monthlyRowIntSegment struct {
	Base             monthlyRowBase `gorm:"embedded"`
	SegmentStart     int64          `gorm:"column:segment_start"`
	SegmentEnd       int64          `gorm:"column:segment_end"`
	PriceWindowStart int64          `gorm:"column:price_window_start"`
}

type monthlyRowTimeSegment struct {
	Base             monthlyRowBase `gorm:"embedded"`
	SegmentStart     string         `gorm:"column:segment_start"`
	SegmentEnd       string         `gorm:"column:segment_end"`
	PriceWindowStart string         `gorm:"column:price_window_start"`
}

func baseOf(row ChannelMarginMonthly, month string) monthlyRowBase {
	return monthlyRowBase{
		Month:            row.Month,
		ChannelId:        row.ChannelId,
		ChannelName:      row.ChannelName,
		UserId:           row.UserId,
		Username:         row.Username,
		ModelName:        row.ModelName,
		DiscountRatio:    row.DiscountRatio,
		GroupRatio:       row.GroupRatio,
		Requests:         row.Requests,
		PromptTokens:     row.PromptTokens,
		CompletionTokens: row.CompletionTokens,
		RevenueQuota:     row.RevenueQuota,
		ListQuota:        row.ListQuota,
		ComputedAt:       row.ComputedAt,
	}
}

// monthlyRowsPayload 按库里的时间段列类型构造插入载荷。
// 每行可以有自己的跑批区间（按进价生效窗口切片）；旧调用方没有填区间时回退到整月。
func monthlyRowsPayload(month string, rows []ChannelMarginMonthly) any {
	monthStart, monthEnd, ok := monthBounds(month)
	kind := segmentColumns().kind
	if !ok || kind == segmentKindMissing {
		payload := make([]monthlyRowBase, 0, len(rows))
		for _, row := range rows {
			payload = append(payload, baseOf(row, month))
		}
		return &payload
	}

	switch kind {
	case segmentKindInt:
		payload := make([]monthlyRowIntSegment, 0, len(rows))
		for _, row := range rows {
			start, end, windowStart := row.SegmentStartUnix, row.SegmentEndUnix, row.PriceWindowStartUnix
			if start <= 0 || end <= 0 {
				start, end = monthStart, monthEnd
			}
			if windowStart <= 0 {
				windowStart = start
			}
			_, startVal, endVal, windowVal, _ := SegmentWriteValuesAt(start, end, windowStart)
			payload = append(payload, monthlyRowIntSegment{
				Base:             baseOf(row, month),
				SegmentStart:     startVal.(int64),
				SegmentEnd:       endVal.(int64),
				PriceWindowStart: windowVal.(int64),
			})
		}
		return &payload
	default:
		payload := make([]monthlyRowTimeSegment, 0, len(rows))
		for _, row := range rows {
			start, end, windowStart := row.SegmentStartUnix, row.SegmentEndUnix, row.PriceWindowStartUnix
			if start <= 0 || end <= 0 {
				start, end = monthStart, monthEnd
			}
			if windowStart <= 0 {
				windowStart = start
			}
			_, startVal, endVal, windowVal, _ := SegmentWriteValuesAt(start, end, windowStart)
			payload = append(payload, monthlyRowTimeSegment{
				Base:             baseOf(row, month),
				SegmentStart:     startVal.(string),
				SegmentEnd:       endVal.(string),
				PriceWindowStart: windowVal.(string),
			})
		}
		return &payload
	}
}

func monthBounds(month string) (int64, int64, bool) {
	t, err := time.ParseInLocation("2006-01", strings.TrimSpace(month), time.Local)
	if err != nil {
		return 0, 0, false
	}
	return t.Unix(), t.AddDate(0, 1, 0).Unix(), true
}

// ClearChannelMarginMonthly 清掉某个月的明细（跑批重算前使用）。
func ClearChannelMarginMonthly(month string) error {
	if month == "" {
		return nil
	}
	return DB.Where("month = ?", month).Delete(&ChannelMarginMonthly{}).Error
}
