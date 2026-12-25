package service

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	// MonthKeyLayout 是月度报表的月份键格式，与前端选择器一致。
	MonthKeyLayout = "2006-01"

	// 默认跑批时间：每月 1 日 05:00，往后留 3 天容错窗口（服务器当天没起来也能补上）。
	defaultMonthlyMarginDay        = 1
	defaultMonthlyMarginHour       = 5
	defaultMonthlyMarginWindowDays = 3

	// 每批只扫一个时间片，扫完歇一会儿再扫下一片，避免一次性把日志库拖满。
	defaultMonthlyMarginChunkHours = 6
	defaultMonthlyMarginChunkSleep = 1500 * time.Millisecond
)

// MonthKey 把时间格式化成自然月键，例如 2026-11。
func MonthKey(t time.Time) string {
	return t.Format(MonthKeyLayout)
}

// PreviousMonthKey 返回给定时间的上一个自然月键。
func PreviousMonthKey(t time.Time) string {
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	return MonthKey(first.AddDate(0, -1, 0))
}

// NextMonthKey 返回给定时间所在月份的下一个自然月键。
func NextMonthKey(t time.Time) string {
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	return MonthKey(first.AddDate(0, 1, 0))
}

// MonthRange 返回自然月的 [起, 止) 时间戳，按服务器本地时区切分。
func MonthRange(month string) (int64, int64, error) {
	start, err := time.ParseInLocation(MonthKeyLayout, strings.TrimSpace(month), time.Local)
	if err != nil {
		return 0, 0, fmt.Errorf("月份格式应为 YYYY-MM: %s", month)
	}
	end := start.AddDate(0, 1, 0)
	return start.Unix(), end.Unix(), nil
}

// MonthlyMarginComputeResult 是一次月度跑批的结果摘要。
type MonthlyMarginComputeResult struct {
	Month      string `json:"month"`
	Rows       int64  `json:"rows"`
	Chunks     int    `json:"chunks"`
	DurationMs int64  `json:"duration_ms"`
}

// MonthlyMarginComputeOptions 控制跑批节奏。
type MonthlyMarginComputeOptions struct {
	ChunkHours time.Duration // 每个查询片的时间长度
	ChunkSleep time.Duration // 片子之间的间隔
	Progress   func(processed, total int)
}

func (o *MonthlyMarginComputeOptions) normalize() {
	if o.ChunkHours <= 0 {
		// 切片越小越温和，可用环境变量调；默认 6 小时一片。
		hours := envInt("CHANNEL_MARGIN_MONTHLY_CHUNK_HOURS", defaultMonthlyMarginChunkHours)
		o.ChunkHours = time.Duration(hours) * time.Hour
	}
	if o.ChunkSleep <= 0 {
		ms := envInt("CHANNEL_MARGIN_MONTHLY_CHUNK_SLEEP_MS", int(defaultMonthlyMarginChunkSleep/time.Millisecond))
		o.ChunkSleep = time.Duration(ms) * time.Millisecond
	}
}

// ComputeChannelMarginMonth 按月聚合消费日志，把结果落到 channel_margin_monthly。
//
// 设计上刻意慢：把整月切成若干时间片，一片一条聚合 SQL，片间 sleep，
// 写完再歇一下，保证跑批期间正常请求不受影响。跑批可被 ctx 中断（系统任务锁丢失时）。
func ComputeChannelMarginMonth(ctx context.Context, month string, opts MonthlyMarginComputeOptions) (*MonthlyMarginComputeResult, error) {
	month = strings.TrimSpace(month)
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, err
	}
	opts.normalize()

	startedAt := time.Now()
	meta := &model.ChannelMarginMonthlyMeta{
		Month:  month,
		Status: model.ChannelMarginMonthlyStatusRunning,
	}
	_ = model.UpsertChannelMarginMonthlyMeta(meta)

	result, computeErr := computeMonthlyMarginRows(ctx, month, start, end, opts)
	if computeErr != nil {
		meta.Status = model.ChannelMarginMonthlyStatusFailed
		meta.Message = computeErr.Error()
		meta.DurationMs = time.Since(startedAt).Milliseconds()
		_ = model.UpsertChannelMarginMonthlyMeta(meta)
		return nil, computeErr
	}

	// 删除旧结果 + 写入新结果放在同一个事务里：要么整月换新，要么保留旧数据，
	// 报表不会读到半个月的中间态，重跑失败也不会把历史月份清空。
	if err := model.ReplaceChannelMarginMonthlyRows(month, result.rows); err != nil {
		meta.Status = model.ChannelMarginMonthlyStatusFailed
		meta.Message = err.Error()
		meta.DurationMs = time.Since(startedAt).Milliseconds()
		_ = model.UpsertChannelMarginMonthlyMeta(meta)
		return nil, err
	}

	summary := &MonthlyMarginComputeResult{
		Month:      month,
		Rows:       int64(len(result.rows)),
		Chunks:     result.chunks,
		DurationMs: int64(time.Since(startedAt).Milliseconds()),
	}
	meta.Status = model.ChannelMarginMonthlyStatusSucceeded
	meta.Message = ""
	meta.GeneratedAt = common.GetTimestamp()
	meta.RowCount = summary.Rows
	meta.DurationMs = summary.DurationMs
	if err := model.UpsertChannelMarginMonthlyMeta(meta); err != nil {
		return nil, err
	}
	return summary, nil
}

type monthlyComputeState struct {
	rows   []model.ChannelMarginMonthly
	chunks int
}

func computeMonthlyMarginRows(ctx context.Context, month string, start, end int64, opts MonthlyMarginComputeOptions) (*monthlyComputeState, error) {
	aggs := make(map[string]logCostAgg)

	window := int64(opts.ChunkHours.Seconds())
	if window <= 0 {
		window = int64((defaultMonthlyMarginChunkHours * time.Hour).Seconds())
	}
	processed := 0
	state := &monthlyComputeState{}

	// 先按进价生效时间切价格窗口，再在每个窗口内部按小时切片扫描，
	// 这样同一个月里前后两版进价会落到不同的 segment_* 行上。
	costRows, _ := model.GetChannelModelCosts(0)
	costHistories, _ := model.ListAllChannelModelCostHistories()
	costVersions := newChannelCostVersionIndex(costRows, costHistories)
	windows := costWindows(start, end, costVersions)
	if len(windows) == 0 {
		return nil, fmt.Errorf("月度毛利窗口为空: %s", month)
	}

	for _, priceWindow := range windows {
		windowAggs := make(map[string]logCostAgg)
		for chunkStart := priceWindow.Start; chunkStart < priceWindow.End; chunkStart += window {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			chunkEnd := chunkStart + window
			if chunkEnd > priceWindow.End {
				chunkEnd = priceWindow.End
			}

			var chunkAg []logCostAgg
			query := marginLogDB().Model(&model.Log{}).
				Select(fmt.Sprintf(`channel_id, model_name, user_id,
					%s as discount_ratio, %s as group_ratio,
					COUNT(*) as requests,
					SUM(prompt_tokens) as prompt_tokens,
					SUM(completion_tokens) as completion_tokens,
					SUM(quota) as revenue_quota,
					MIN(created_at) as first_request_at,
					MAX(created_at) + 1 as last_request_at`,
					discountRatioExpr(), groupRatioExpr())).
				Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, chunkStart, chunkEnd).
				Group("channel_id, model_name, user_id, discount_ratio, group_ratio")
			if err := query.Scan(&chunkAg).Error; err != nil {
				return nil, err
			}

			for i := range chunkAg {
				// 月度表的折扣来自日志，1 也是真实的历史值，读表时不能再回填。
				chunkAg[i].DiscountAuthoritative = true
				mergeLogCostAgg(windowAggs, chunkAg[i])
			}
			state.chunks++
			processed += int(chunkEnd - chunkStart)

			if opts.Progress != nil {
				opts.Progress(processed, int(end-start))
			}
			if processed < int(end-start) {
				if err := sleepWithContext(ctx, opts.ChunkSleep); err != nil {
					return nil, err
				}
			}
		}

		// 同一个价格窗口跨多个小时片段的数字合并完，再打上这个窗口的时间段。
		// 时间段优先使用真实的首末请求时间；只有该窗口没有日志时才退回价格窗口边界。
		// 这样报表不会再出现“12-18 20:55 ~ 12-21 15:40”这种由别渠道改价切出来的空区间。
		for key, agg := range windowAggs {
			agg.SegmentStartUnix = priceWindow.Start
			agg.SegmentEndUnix = priceWindow.End
			agg.PriceWindowStartUnix = priceWindow.Start
			if agg.FirstRequestAt > 0 && agg.LastRequestAt > agg.FirstRequestAt {
				agg.SegmentStartUnix = agg.FirstRequestAt
				agg.SegmentEndUnix = agg.LastRequestAt
			}
			agg.SegmentStart = formatMarginTime(agg.SegmentStartUnix)
			agg.SegmentEnd = formatMarginTime(agg.SegmentEndUnix)
			agg.PriceWindowStart = formatMarginTime(priceWindow.Start)
			aggs[marginKey(priceWindow.Start, key)] = agg
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state.rows = monthlyRowsFromAggs(month, aggs, costVersions)
	return state, nil
}

func formatMarginTime(unix int64) string {
	return time.Unix(unix, 0).In(time.Local).Format("2006-01-02 15:04")
}

// mergeLogCostAgg 把同一个桶（渠道×模型×用户×折扣×分组倍率）跨时间片的数字累加起来。
func mergeLogCostAgg(target map[string]logCostAgg, agg logCostAgg) {
	if agg.DiscountRatio <= 0 {
		agg.DiscountRatio = 1
	}
	if agg.GroupRatio <= 0 {
		agg.GroupRatio = 1
	}
	key := marginKey(agg.ChannelId, agg.ModelName, agg.UserId, agg.DiscountRatio, agg.GroupRatio)
	merged, ok := target[key]
	if !ok {
		merged = logCostAgg{
			ChannelId:             agg.ChannelId,
			ModelName:             agg.ModelName,
			UserId:                agg.UserId,
			DiscountRatio:         agg.DiscountRatio,
			GroupRatio:            agg.GroupRatio,
			DiscountAuthoritative: agg.DiscountAuthoritative,
			FirstRequestAt:        agg.FirstRequestAt,
			LastRequestAt:         agg.LastRequestAt,
		}
	}
	merged.Requests += agg.Requests
	merged.PromptTokens += agg.PromptTokens
	merged.CompletionTokens += agg.CompletionTokens
	merged.RevenueQuota += agg.RevenueQuota
	if agg.FirstRequestAt > 0 && (merged.FirstRequestAt == 0 || agg.FirstRequestAt < merged.FirstRequestAt) {
		merged.FirstRequestAt = agg.FirstRequestAt
	}
	if agg.LastRequestAt > merged.LastRequestAt {
		merged.LastRequestAt = agg.LastRequestAt
	}
	merged.DiscountAuthoritative = merged.DiscountAuthoritative || agg.DiscountAuthoritative
	target[key] = merged
}

func monthlyRowsFromAggs(month string, aggs map[string]logCostAgg, costs *channelCostVersionIndex) []model.ChannelMarginMonthly {
	now := common.GetTimestamp()
	// 跑批仍按小时间片扫描，避免一次性拖垮数据库；但写表时按“真实变化”合并：
	// 渠道 × 模型 × 用户 × 出价折扣 × 分组倍率 × 进价数值。
	// 别的渠道改价、或者同价重复保存一版，不会再把当前渠道拆出多条记录。
	merged := make(map[string]*model.ChannelMarginMonthly, len(aggs))
	for _, agg := range aggs {
		cfg, _ := costs.at(agg.ChannelId, agg.ModelName, agg.PriceWindowStartUnix)
		signature := channelCostSignature(cfg)
		key := marginKey(agg.ChannelId, agg.ModelName, agg.UserId, agg.DiscountRatio, agg.GroupRatio, signature)
		row, ok := merged[key]
		if !ok {
			row = &model.ChannelMarginMonthly{
				Month:                month,
				ChannelId:            agg.ChannelId,
				UserId:               agg.UserId,
				ModelName:            agg.ModelName,
				DiscountRatio:        agg.DiscountRatio,
				GroupRatio:           agg.GroupRatio,
				ComputedAt:           now,
				SegmentStartUnix:     agg.SegmentStartUnix,
				SegmentEndUnix:       agg.SegmentEndUnix,
				PriceWindowStartUnix: agg.PriceWindowStartUnix,
			}
			merged[key] = row
		}
		row.Requests += agg.Requests
		row.PromptTokens += agg.PromptTokens
		row.CompletionTokens += agg.CompletionTokens
		row.RevenueQuota += agg.RevenueQuota
		row.ListQuota += listQuotaForAgg(agg)
		if agg.SegmentStartUnix > 0 && (row.SegmentStartUnix == 0 || agg.SegmentStartUnix < row.SegmentStartUnix) {
			row.SegmentStartUnix = agg.SegmentStartUnix
		}
		if agg.SegmentEndUnix > row.SegmentEndUnix {
			row.SegmentEndUnix = agg.SegmentEndUnix
		}
		if agg.PriceWindowStartUnix > 0 && (row.PriceWindowStartUnix == 0 || agg.PriceWindowStartUnix < row.PriceWindowStartUnix) {
			row.PriceWindowStartUnix = agg.PriceWindowStartUnix
		}
	}

	rows := make([]model.ChannelMarginMonthly, 0, len(merged))
	for _, row := range merged {
		rows = append(rows, *row)
	}
	// 稳定排序，便于对账与重现。
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ChannelId != rows[j].ChannelId {
			return rows[i].ChannelId < rows[j].ChannelId
		}
		if rows[i].ModelName != rows[j].ModelName {
			return rows[i].ModelName < rows[j].ModelName
		}
		if rows[i].UserId != rows[j].UserId {
			return rows[i].UserId < rows[j].UserId
		}
		if rows[i].DiscountRatio != rows[j].DiscountRatio {
			return rows[i].DiscountRatio < rows[j].DiscountRatio
		}
		if rows[i].GroupRatio != rows[j].GroupRatio {
			return rows[i].GroupRatio < rows[j].GroupRatio
		}
		return rows[i].PriceWindowStartUnix < rows[j].PriceWindowStartUnix
	})
	return rows
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// GetMonthlyMarginReport 读取某个月的跑批结果并还原成报表。
//
// 读表只做内存聚合，不再扫日志库，打开页面是毫秒级。
// 成本按每行所属的进价生效窗口选版本，所以管理员新增进价版本后，历史月份
// 的成本仍然按当时的进价回算。
//
// userIds 非空时只保留名单里的用户；excludeUserIds 里的用户在进内存聚合前就被剔除，
// 因此汇总卡片也是过滤后的口径。
func GetMonthlyMarginReport(month, dimension string, channelId int, userIds []int, excludeUserIds []int) (*GrossMarginReport, error) {
	month = strings.TrimSpace(month)
	if month == "" {
		month = PreviousMonthKey(time.Now())
	}
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, err
	}
	switch dimension {
	case GrossMarginDimensionChannel, GrossMarginDimensionChannelUser, GrossMarginDimensionUser:
	default:
		dimension = GrossMarginDimensionChannelUser
	}

	rows, err := model.GetChannelMarginMonthlyRows(month)
	if err != nil {
		return nil, err
	}
	// 时间段三列不在 ChannelMarginMonthly 上（避免 AutoMigrate 改线上表），单独读一次。
	segments := model.GetChannelMarginMonthlySegments(month)
	selected := make(map[int]bool, len(userIds))
	for _, id := range userIds {
		if id > 0 {
			selected[id] = true
		}
	}
	excluded := make(map[int]bool, len(excludeUserIds))
	for _, id := range excludeUserIds {
		if id > 0 {
			excluded[id] = true
		}
	}

	aggs := make([]logCostAgg, 0, len(rows))
	for _, row := range rows {
		if channelId > 0 && row.ChannelId != channelId {
			continue
		}
		if len(selected) > 0 && !selected[row.UserId] {
			continue
		}
		if excluded[row.UserId] {
			continue
		}
		seg := segments[row.Id]
		startText := normalizeSegmentValue(seg.SegmentStart)
		endText := normalizeSegmentValue(seg.SegmentEnd)
		windowText := normalizeSegmentValue(seg.PriceWindowStart)
		windowUnix := segmentUnix(seg.PriceWindowStart)
		if windowUnix <= 0 {
			windowUnix = segmentUnix(seg.SegmentStart)
		}
		aggs = append(aggs, logCostAgg{
			ChannelId:             row.ChannelId,
			ModelName:             row.ModelName,
			UserId:                row.UserId,
			DiscountRatio:         row.DiscountRatio,
			GroupRatio:            row.GroupRatio,
			Requests:              row.Requests,
			PromptTokens:          row.PromptTokens,
			CompletionTokens:      row.CompletionTokens,
			RevenueQuota:          row.RevenueQuota,
			SegmentStart:          startText,
			SegmentEnd:            endText,
			PriceWindowStart:      windowText,
			PriceWindowStartUnix:  windowUnix,
			DiscountAuthoritative: true,
		})
	}

	report := buildGrossMarginReport(GrossMarginFilter{
		Start:          start,
		End:            end,
		ChannelId:      channelId,
		UserIds:        userIds,
		ExcludeUserIds: excludeUserIds,
		Dimension:      dimension,
	}, aggs)
	report.Month = month

	meta, err := model.GetChannelMarginMonthlyMeta(month)
	if err == nil && meta != nil && meta.Status == model.ChannelMarginMonthlyStatusSucceeded {
		report.Generated = true
		report.GeneratedAt = meta.GeneratedAt
	}
	return report, nil
}

// ChannelMarginBatchDue 判断定时跑批是否到期。
//
// 规则：每月 1 日 05:00 起，最多往后 3 天，若上个月还没有成功跑完就补跑。
// 具体日期/小时/窗口可用环境变量覆盖，方便运维调整。
func ChannelMarginBatchDue(now time.Time) bool {
	month := PreviousMonthKey(now)
	meta, err := model.GetChannelMarginMonthlyMeta(month)
	if err != nil {
		return false
	}
	if meta != nil && meta.Status == model.ChannelMarginMonthlyStatusSucceeded {
		return false
	}

	day := envInt("CHANNEL_MARGIN_MONTHLY_BATCH_DAY", defaultMonthlyMarginDay)
	hour := envInt("CHANNEL_MARGIN_MONTHLY_BATCH_HOUR", defaultMonthlyMarginHour)
	window := envInt("CHANNEL_MARGIN_MONTHLY_WINDOW_DAYS", defaultMonthlyMarginWindowDays)
	if window < 1 {
		window = 1
	}
	if day < 1 || day > 28 {
		day = 1
	}
	if hour < 0 || hour > 23 {
		hour = 5
	}

	if now.Day() < day {
		return false
	}
	if now.Day() > day+window-1 {
		return false
	}
	// 起始当天要等到设定的小时；窗口内的后续日期随时可以补跑。
	if now.Day() == day && now.Hour() < hour {
		return false
	}
	return true
}

func envInt(key string, fallback int) int {
	if value, err := strconv.Atoi(strings.TrimSpace(common.GetEnvOrDefaultString(key, ""))); err == nil && value > 0 {
		return value
	}
	return fallback
}
