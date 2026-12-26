package service

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"gorm.io/gorm"
)

// marginLogDB 返回消费日志所在的库。拆库部署时日志在 LOG_DB，主库读不到。
func marginLogDB() *gorm.DB {
	if model.LOG_DB != nil {
		return model.LOG_DB
	}
	return model.DB
}

var (
	reExprInputPrice  = regexp.MustCompile(`(?:^|[^A-Za-z_])p\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reExprOutputPrice = regexp.MustCompile(`(?:^|[^A-Za-z_])c\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
)

// 毛利报表的展示维度。
//   - channel      渠道 × 模型（历史默认视图）
//   - channel_user 渠道 × 模型 × 用户（看单个客户在某渠道某模型上是否亏）
//   - user         用户 × 模型（同一客户跨渠道汇总）
const (
	GrossMarginDimensionChannel     = "channel"
	GrossMarginDimensionChannelUser = "channel_user"
	GrossMarginDimensionUser        = "user"
)

// parseExprUnitPrices 从 tiered_expr 表达式里解析 p/c 的单价（$/1M tokens）。
// 例：tier("base", p * 13 + c * 68 + cr * 1.3) → (13, 68)。
func parseExprUnitPrices(expr string) (float64, float64, bool) {
	inMatch := reExprInputPrice.FindStringSubmatch(expr)
	outMatch := reExprOutputPrice.FindStringSubmatch(expr)
	if inMatch == nil || outMatch == nil {
		return 0, 0, false
	}
	inPrice, errIn := strconv.ParseFloat(inMatch[1], 64)
	outPrice, errOut := strconv.ParseFloat(outMatch[1], 64)
	if errIn != nil || errOut != nil || inPrice <= 0 || outPrice <= 0 {
		return 0, 0, false
	}
	return inPrice, outPrice, true
}

// GrossMarginRow 是一行毛利明细。用户维度打开时 UserId/Username 有值，
// 汇总行（渠道维度、用户维度里被折叠掉的另一半）为 0/空。
type GrossMarginRow struct {
	ChannelId        int     `json:"channel_id"`
	ChannelName      string  `json:"channel_name"`
	ChannelRemark    string  `json:"channel_remark"`
	UserId           int     `json:"user_id"`
	Username         string  `json:"username"`
	UserRemark       string  `json:"user_remark"`
	ModelName        string  `json:"model_name"`
	SegmentStart     string  `json:"segment_start"`
	SegmentEnd       string  `json:"segment_end"`
	PriceWindowStart string  `json:"price_window_start"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	RevenueQuota     int64   `json:"revenue_quota"`
	ListQuota        int64   `json:"list_quota"`         // 按日志记录的实际折扣还原出的官方原价
	DiscountRatio    float64 `json:"discount_ratio"`     // 实际生效折扣 = 实收 / 原价（含用户折扣与分组倍率）
	BidDiscountRatio float64 `json:"bid_discount_ratio"` // 客户出价折扣：只取客户折扣，未配置按 1
	CostQuota        int64   `json:"cost_quota"`
	GrossQuota       int64   `json:"gross_quota"`
	MarginRate       float64 `json:"margin_rate"`
	HasCost          bool    `json:"has_cost"`
	CostMode         string  `json:"cost_mode"`
	CostRatio        float64 `json:"cost_ratio"`
	CostRemark       string  `json:"cost_remark"`
}

type GrossMarginReport struct {
	Start               int64            `json:"start"`
	End                 int64            `json:"end"`
	Month               string           `json:"month,omitempty"`        // 自然月报表的统计月份，形如 2026-11
	Generated           bool             `json:"generated,omitempty"`    // 该月是否已有跑批结果
	GeneratedAt         int64            `json:"generated_at,omitempty"` // 跑批完成时间
	Dimension           string           `json:"dimension"`
	ChannelId           int              `json:"channel_id"`
	UserId              int              `json:"user_id"`
	Items               []GrossMarginRow `json:"items"`
	TotalRevenueQuota   int64            `json:"total_revenue_quota"`
	TotalListQuota      int64            `json:"total_list_quota"`
	TotalDiscountRatio  float64          `json:"total_discount_ratio"`
	CoveredRevenueQuota int64            `json:"covered_revenue_quota"`
	TotalCostQuota      int64            `json:"total_cost_quota"`
	TotalGrossQuota     int64            `json:"total_gross_quota"`
	TotalMarginRate     float64          `json:"total_margin_rate"`
	UncoveredModels     []string         `json:"uncovered_models"`
}

// GrossMarginFilter 描述一次报表查询。
type GrossMarginFilter struct {
	Start          int64
	End            int64
	ChannelId      int
	UserId         int
	UserIds        []int // 多选用户筛选；非空时优先于 UserId
	ExcludeUserIds []int
	Dimension      string
}

// ComputeCostQuota 按 token 全价口径计算成本，供绝对单价模式和兜底场景使用。
// ratio 模式：成本 = 官方基准配额 × 进价折扣；基准配额 = (p*mr + c*mr*cr) × QuotaPerUnit / 1e6。
// price 模式：成本 = (p*输入单价 + c*输出单价) × QuotaPerUnit / 1e6，单价单位 $/1M tokens。
func ComputeCostQuota(cost *model.ChannelModelCost, modelRatio, completionRatio float64, hasModelRatio bool, promptTokens, completionTokens int64) (int64, bool) {
	if cost == nil {
		return 0, false
	}
	switch cost.CostMode {
	case model.ChannelCostModePrice:
		value := (float64(promptTokens)*cost.InputPrice + float64(completionTokens)*cost.OutputPrice) * common.QuotaPerUnit / 1e6
		if value < 0 {
			return 0, false
		}
		return int64(math.Round(value)), true
	case model.ChannelCostModeRatio:
		if !hasModelRatio || modelRatio <= 0 {
			return 0, false
		}
		base := (float64(promptTokens)*modelRatio + float64(completionTokens)*modelRatio*completionRatio) * common.QuotaPerUnit / 1e6
		value := base * cost.CostRatio
		if value < 0 {
			return 0, false
		}
		return int64(math.Round(value)), true
	default:
		return 0, false
	}
}

// logCostAgg 是「渠道 × 模型 × 用户 × 实际折扣 × 分组倍率」的聚合桶。
//
// 折扣和分组倍率都取自日志 other 里记录的当时值，而不是现在的配置：
// 客户折扣是会改的，用今天的折扣去还原上个月的流水，成本必然算错。
type logCostAgg struct {
	ChannelId        int     `json:"channel_id"`
	ModelName        string  `json:"model_name"`
	UserId           int     `json:"user_id"`
	DiscountRatio    float64 `json:"discount_ratio"`
	GroupRatio       float64 `json:"group_ratio"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	RevenueQuota     int64   `json:"revenue_quota"`
	// 时间段只来自月度表（跑批写入）；实时查询路径没有这段信息，留空。
	SegmentStart     string `json:"segment_start"`
	SegmentEnd       string `json:"segment_end"`
	PriceWindowStart string `json:"price_window_start"`
	// 跑批内部用 unix 秒，避免格式化字符串再解析；读月度表时由时间段字符串补。
	SegmentStartUnix     int64 `json:"-"`
	SegmentEndUnix       int64 `json:"-"`
	PriceWindowStartUnix int64 `json:"-"`
	// 月度表里的折扣是当时日志记录的真实事实，读表时不能再拿“当前客户折扣”回填；
	// 实时查询（日志字段缺失）仍允许按当前配置兜底。
	DiscountAuthoritative bool  `json:"-"`
	FirstRequestAt        int64 `json:"-"`
	LastRequestAt         int64 `json:"-"`
}

// listQuotaForAgg 把实收复原成官方原价。
// 日志里的 quota 已经扣过用户折扣和分组倍率（还有缓存命中折扣），
// 除回去就是「如果按官方全价卖该收多少」，进价折扣乘在这个基数上才对。
func listQuotaForAgg(agg logCostAgg) float64 {
	denom := agg.DiscountRatio * agg.GroupRatio
	if agg.RevenueQuota <= 0 || denom <= 0 {
		return 0
	}
	return float64(agg.RevenueQuota) / denom
}

// costForAgg 计算一条聚合记录的上游成本。
//
// ratio 模式优先用实收反推（见 listQuotaForAgg）：quota 已包含缓存命中折扣等
// 真实消耗结构，比拿 prompt_tokens 按全价算准得多（kimi 这类缓存折扣大的模型尤其明显）。
// 免费用户或零收入请求无法反推时，退回 token 全价口径。
func costForAgg(cfg *model.ChannelModelCost, agg logCostAgg) (int64, bool) {
	if cfg == nil {
		return 0, false
	}
	switch cfg.CostMode {
	case model.ChannelCostModePrice:
		value := (float64(agg.PromptTokens)*cfg.InputPrice + float64(agg.CompletionTokens)*cfg.OutputPrice) * common.QuotaPerUnit / 1e6
		if value < 0 {
			return 0, false
		}
		return int64(math.Round(value)), true
	case model.ChannelCostModeRatio:
		if list := listQuotaForAgg(agg); list > 0 {
			return int64(math.Round(list * cfg.CostRatio)), true
		}
		if modelRatio, ok, _ := ratio_setting.GetModelRatio(agg.ModelName); ok && modelRatio > 0 {
			completionRatio := ratio_setting.GetCompletionRatio(agg.ModelName)
			base := (float64(agg.PromptTokens)*modelRatio + float64(agg.CompletionTokens)*modelRatio*completionRatio) * common.QuotaPerUnit / 1e6
			return int64(math.Round(base * cfg.CostRatio)), true
		}
		if expr, ok := billing_setting.GetBillingExpr(agg.ModelName); ok {
			if inPrice, outPrice, parsed := parseExprUnitPrices(expr); parsed {
				value := (float64(agg.PromptTokens)*inPrice + float64(agg.CompletionTokens)*outPrice) * common.QuotaPerUnit / 1e6 * cfg.CostRatio
				return int64(math.Round(value)), true
			}
		}
		return 0, false
	default:
		return 0, false
	}
}

// marginAcc 是聚合过程中的累加器，最终转成 GrossMarginRow。
type marginAcc struct {
	ChannelId         int
	ChannelName       string
	ChannelRemark     string
	UserId            int
	Username          string
	UserRemark        string
	ModelName         string
	SegmentStart      string
	SegmentEnd        string
	PriceWindowStart  string
	Requests          int64
	PromptTokens      int64
	CompletionTokens  int64
	RevenueQuota      int64
	ListQuota         float64
	BidDiscountWeight float64
	CostQuota         int64
	CostMode          string
	CostRatio         float64
	CostRemark        string
	Missing           bool
}

func (a *marginAcc) toRow() GrossMarginRow {
	row := GrossMarginRow{
		ChannelId:        a.ChannelId,
		ChannelName:      a.ChannelName,
		ChannelRemark:    a.ChannelRemark,
		UserId:           a.UserId,
		Username:         a.Username,
		UserRemark:       a.UserRemark,
		ModelName:        a.ModelName,
		SegmentStart:     a.SegmentStart,
		SegmentEnd:       a.SegmentEnd,
		PriceWindowStart: a.PriceWindowStart,
		Requests:         a.Requests,
		PromptTokens:     a.PromptTokens,
		CompletionTokens: a.CompletionTokens,
		RevenueQuota:     a.RevenueQuota,
		ListQuota:        int64(math.Round(a.ListQuota)),
		CostQuota:        a.CostQuota,
		CostMode:         a.CostMode,
		CostRatio:        a.CostRatio,
		CostRemark:       a.CostRemark,
		HasCost:          !a.Missing,
	}
	if a.ListQuota > 0 {
		row.DiscountRatio = float64(a.RevenueQuota) / a.ListQuota
		row.BidDiscountRatio = a.BidDiscountWeight / a.ListQuota
	} else {
		// 没有原价数据时，出价折扣按「未配置客户折扣」处理。
		row.BidDiscountRatio = 1
	}
	if row.HasCost {
		row.GrossQuota = a.RevenueQuota - a.CostQuota
		if a.RevenueQuota > 0 {
			row.MarginRate = float64(row.GrossQuota) / float64(a.RevenueQuota)
		}
	}
	return row
}

// numericFromOther 生成「从日志 other 里取一个数字，取不到就用 fallback」的 SQL 表达式。
//
// fastPath 是一个廉价的字符串判断：命中时直接返回 fallback，不再解析整条 JSON。
// 这是性能关键——日志 other 有好几 KB，全量 JSON 解析在 74 万行/7 天时会把报表拖到 90 秒；
// 绝大多数流水既没有客户折扣、分组倍率也是 1，能跳过就跳过。
// 两个函数名按方言切换：线上 MySQL 走 JSON_EXTRACT/JSON_VALID，单元测试的 sqlite 走 json_extract/json_valid。
func numericFromOther(path, fastPath, fallback string) string {
	fn, fnValid, cast := "JSON_EXTRACT", "JSON_VALID", "DECIMAL(20,6)"
	if model.DB != nil && model.DB.Dialector.Name() == "sqlite" {
		fn, fnValid, cast = "json_extract", "json_valid", "REAL"
	}
	return fmt.Sprintf(
		"COALESCE(CAST(CASE WHEN %s THEN %s WHEN %s(other) THEN %s(other, '%s') END AS %s), %s)",
		fastPath, fallback, fnValid, fn, path, cast, fallback)
}

// discountRatioExpr 取日志记录的实际客户折扣；没有该字段（未配折扣或老流水）当 1。
func discountRatioExpr() string {
	return numericFromOther("$.user_discounts.ratio", `other NOT LIKE '%"user_discounts"%'`, "1")
}

// groupRatioExpr 取日志记录的分组倍率；JSON 里写成 1（整数）时直接走快速路径，
// 免得为了一个恒等于 1 的字段解析整条 JSON。写成 1.0 之类的非常规格式会落到解析分支，结果仍然正确。
func groupRatioExpr() string {
	return numericFromOther(
		"$.group_ratio",
		`(other LIKE '%"group_ratio":1,%' OR other LIKE '%"group_ratio":1}%')`,
		"1")
}

func marginKey(parts ...any) string {
	key := ""
	for _, part := range parts {
		key += fmt.Sprintf("%v\x00", part)
	}
	return key
}

// 报表是一次重查询（几十万行日志），同一个筛选条件短时间内重复打开没必要反复扫表。
var (
	grossMarginCacheMu sync.Mutex
	grossMarginCache   = map[string]grossMarginCacheEntry{}
)

const grossMarginCacheTTL = 90 * time.Second

type grossMarginCacheEntry struct {
	report  *GrossMarginReport
	expires time.Time
}

func grossMarginCacheKey(filter GrossMarginFilter) string {
	dbKey := "nil"
	if model.DB != nil {
		dbKey = fmt.Sprintf("%p", model.DB)
	}
	return fmt.Sprintf("%s|%d|%d|%d|%d|%s|%s|%s", dbKey, filter.Start, filter.End, filter.ChannelId, filter.UserId, excludeKeyPart(filter.UserIds), filter.Dimension, excludeKeyPart(filter.ExcludeUserIds))
}

// excludeKeyPart 把排除名单排好序拼成稳定字符串，保证同一组名单顺序不同也没关系。
func excludeKeyPart(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	sorted := append([]int(nil), ids...)
	sort.Ints(sorted)
	parts := make([]string, 0, len(sorted))
	for _, id := range sorted {
		parts = append(parts, strconv.Itoa(id))
	}
	return strings.Join(parts, ",")
}

func cloneGrossMarginReport(r *GrossMarginReport) *GrossMarginReport {
	if r == nil {
		return nil
	}
	copied := *r
	copied.Items = append([]GrossMarginRow(nil), r.Items...)
	copied.UncoveredModels = append([]string(nil), r.UncoveredModels...)
	return &copied
}

// InvalidateGrossMarginCache 进价配置变更后立刻作废缓存，避免改了成本还看到旧毛利。
func InvalidateGrossMarginCache() {
	grossMarginCacheMu.Lock()
	grossMarginCache = map[string]grossMarginCacheEntry{}
	grossMarginCacheMu.Unlock()
}

// GetGrossMarginReport 保留旧签名，默认按「渠道 × 模型」维度出报表。
func GetGrossMarginReport(start, end int64, channelId int) (*GrossMarginReport, error) {
	return GetGrossMarginReportWithFilter(GrossMarginFilter{
		Start:     start,
		End:       end,
		ChannelId: channelId,
		Dimension: GrossMarginDimensionChannel,
	})
}

// GetGrossMarginReportWithFilter 只读聚合消费日志，不触碰 relay 计费链路。
//
// 一次查询同时算出「渠道×模型×用户」的明细和两种汇总视图，
// 不同维度只是换一个累加桶，成本口径完全一致：
//
//	官方原价 = 实收 / (日志记录的客户折扣 × 日志记录的分组倍率)
//	上游成本 = 官方原价 × 进价折扣（ratio 模式），或 token × 绝对单价（price 模式）
//	毛利     = 实收 - 上游成本
//
// 同一客户在同一模型上走多个渠道时，「用户×模型」视图会把各渠道累加，
// 渠道之间的进价差异因此不会被平均掉——这正是要点。
func GetGrossMarginReportWithFilter(filter GrossMarginFilter) (*GrossMarginReport, error) {
	dimension := filter.Dimension
	switch dimension {
	case GrossMarginDimensionChannel, GrossMarginDimensionChannelUser, GrossMarginDimensionUser:
	default:
		dimension = GrossMarginDimensionChannelUser
	}
	filter.Dimension = dimension

	cacheKey := grossMarginCacheKey(filter)
	grossMarginCacheMu.Lock()
	if entry, ok := grossMarginCache[cacheKey]; ok {
		if time.Now().Before(entry.expires) {
			grossMarginCacheMu.Unlock()
			return cloneGrossMarginReport(entry.report), nil
		}
		delete(grossMarginCache, cacheKey)
	}
	grossMarginCacheMu.Unlock()

	var aggs []logCostAgg
	query := marginLogDB().Model(&model.Log{}).
		Select(fmt.Sprintf(`channel_id, model_name, user_id,
			%s as discount_ratio, %s as group_ratio,
			COUNT(*) as requests,
			SUM(prompt_tokens) as prompt_tokens,
			SUM(completion_tokens) as completion_tokens,
			SUM(quota) as revenue_quota`,
			discountRatioExpr(), groupRatioExpr())).
		Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, filter.Start, filter.End)
	if filter.ChannelId > 0 {
		query = query.Where("channel_id = ?", filter.ChannelId)
	}
	if len(filter.UserIds) > 0 {
		query = query.Where("user_id IN ?", filter.UserIds)
	} else if filter.UserId > 0 {
		query = query.Where("user_id = ?", filter.UserId)
	}
	if len(filter.ExcludeUserIds) > 0 {
		// 排除名单不进汇总：被排掉的用户既不进行，也不参与 total_*。
		query = query.Where("user_id NOT IN ?", filter.ExcludeUserIds)
	}
	if err := query.Group("channel_id, model_name, user_id, discount_ratio, group_ratio").Scan(&aggs).Error; err != nil {
		return nil, err
	}

	report := buildGrossMarginReport(filter, aggs)

	grossMarginCacheMu.Lock()
	// 缓存不做无界增长：条目很少，顺手清掉过期项即可。
	now := time.Now()
	for key, entry := range grossMarginCache {
		if now.After(entry.expires) {
			delete(grossMarginCache, key)
		}
	}
	grossMarginCache[cacheKey] = grossMarginCacheEntry{report: cloneGrossMarginReport(report), expires: now.Add(grossMarginCacheTTL)}
	grossMarginCacheMu.Unlock()
	return report, nil
}

// channelCostVersion 是一条进价从某个时间点起生效的版本。
type channelCostVersion struct {
	cfg       model.ChannelModelCost
	effective int64
	order     int64
	always    bool
}

// channelCostVersionIndex 以「渠道 × 模型」为键保存时间线。
// 同一渠道同一模型同一时间只命中一个版本；精确模型没到生效时间时，回退到该渠道的 * 通配。
type channelCostVersionIndex struct {
	byChannel map[int]map[string][]channelCostVersion
}

func newChannelCostVersionIndex(rows []model.ChannelModelCost, histories []model.ChannelModelCostHistory) *channelCostVersionIndex {
	idx := &channelCostVersionIndex{byChannel: make(map[int]map[string][]channelCostVersion)}
	current := make(map[string]model.ChannelModelCost, len(rows))
	for _, row := range rows {
		key := marginKey(row.ChannelId, row.ModelName)
		current[key] = row
		if idx.byChannel[row.ChannelId] == nil {
			idx.byChannel[row.ChannelId] = make(map[string][]channelCostVersion)
		}
		if row.EffectiveTime <= 0 {
			// 升级前的配置没有生效时间：按「一直生效」处理，并且不启用历史版本，
			// 避免把旧报表成本突然改掉。
			idx.byChannel[row.ChannelId][row.ModelName] = []channelCostVersion{{
				cfg: row, effective: 0, order: int64(row.Id), always: true,
			}}
			continue
		}
		idx.byChannel[row.ChannelId][row.ModelName] = append(idx.byChannel[row.ChannelId][row.ModelName], channelCostVersion{
			cfg: row, effective: row.EffectiveTime, order: int64(row.Id),
		})
	}

	for _, history := range histories {
		cur, ok := current[marginKey(history.ChannelId, history.ModelName)]
		// 当前配置被删除时不回退历史，保持「删掉即不再计成本」的原行为。
		// 当前配置仍是「一直生效」时也不启用历史，避免存量报表被改写。
		if !ok || cur.EffectiveTime <= 0 || history.EffectiveTime <= 0 {
			continue
		}
		// 历史版本必须全部进入时间线。即使当前配置的生效时间被误填成更早时间，
		// 也不能把更晚的历史版本悄悄丢掉；否则报表会一直按旧价算，且看不出来。
		// 保存入口会拒绝新的倒挂配置，这里负责把已经存在的倒挂历史尽量还原。
		idx.byChannel[history.ChannelId][history.ModelName] = append(
			idx.byChannel[history.ChannelId][history.ModelName],
			channelCostVersion{
				cfg: model.ChannelModelCost{
					Id: int(history.Id), ChannelId: history.ChannelId, ModelName: history.ModelName,
					CostMode: history.CostMode, CostRatio: history.CostRatio,
					InputPrice: history.InputPrice, OutputPrice: history.OutputPrice,
					Remark: history.Remark, EffectiveTime: history.EffectiveTime,
				},
				effective: history.EffectiveTime, order: history.Id,
			},
		)
	}

	for channelId := range idx.byChannel {
		for modelName, versions := range idx.byChannel[channelId] {
			sort.Slice(versions, func(i, j int) bool {
				if versions[i].effective != versions[j].effective {
					return versions[i].effective < versions[j].effective
				}
				return versions[i].order < versions[j].order
			})
			idx.byChannel[channelId][modelName] = versions
		}
	}
	return idx
}

func (idx *channelCostVersionIndex) lookup(channelId int, modelName string, at int64) *model.ChannelModelCost {
	if idx == nil {
		return nil
	}
	versions := idx.byChannel[channelId][modelName]
	if len(versions) == 0 {
		return nil
	}
	if versions[0].always {
		cfg := versions[0].cfg
		return &cfg
	}
	var found *model.ChannelModelCost
	for i := range versions {
		if versions[i].effective > at {
			break
		}
		cfg := versions[i].cfg
		found = &cfg
	}
	return found
}

func (idx *channelCostVersionIndex) at(channelId int, modelName string, at int64) (*model.ChannelModelCost, bool) {
	if cfg := idx.lookup(channelId, modelName, at); cfg != nil {
		return cfg, true
	}
	if cfg := idx.lookup(channelId, model.ChannelCostWildcard, at); cfg != nil {
		return cfg, true
	}
	return nil, false
}

func (idx *channelCostVersionIndex) collectBoundaries(start, end int64, dst map[int64]struct{}) {
	if idx == nil || end <= start {
		return
	}
	for _, models := range idx.byChannel {
		for _, versions := range models {
			for _, version := range versions {
				if version.always || version.effective <= 0 {
					continue
				}
				if version.effective > start && version.effective < end {
					dst[version.effective] = struct{}{}
				}
			}
		}
	}
}

type costWindow struct {
	Start int64
	End   int64
}

// channelCostSignature 是进价的“数值指纹”。同一渠道同一模型即使改了生效时间，
// 只要进价数值没变，仍算同一档价格，月度明细不应再拆一条。
func channelCostSignature(cfg *model.ChannelModelCost) string {
	if cfg == nil {
		return ""
	}
	return fmt.Sprintf("%s|%.6f|%.6f|%.6f", cfg.CostMode, cfg.CostRatio, cfg.InputPrice, cfg.OutputPrice)
}

func costWindows(start, end int64, idx *channelCostVersionIndex) []costWindow {
	if end <= start {
		return nil
	}
	boundaries := make(map[int64]struct{})
	idx.collectBoundaries(start, end, boundaries)
	points := make([]int64, 0, len(boundaries)+2)
	points = append(points, start)
	for ts := range boundaries {
		points = append(points, ts)
	}
	points = append(points, end)
	sort.Slice(points, func(i, j int) bool { return points[i] < points[j] })
	// 去重后转成 [起, 止) 窗口；相邻同值点忽略。
	unique := points[:0]
	for _, ts := range points {
		if len(unique) == 0 || unique[len(unique)-1] != ts {
			unique = append(unique, ts)
		}
	}
	points = unique
	windows := make([]costWindow, 0, len(points)-1)
	for i := 0; i+1 < len(points); i++ {
		if points[i] < points[i+1] {
			windows = append(windows, costWindow{Start: points[i], End: points[i+1]})
		}
	}
	return windows
}

// segmentUnix 把月度表里的时间段值统一解析成 unix 秒；解析失败返回 0。
func segmentUnix(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "0000-00-00") {
		return 0
	}
	if sec, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if sec > 0 {
			return sec
		}
		return 0
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04",
	} {
		if t, err := time.ParseInLocation(layout, trimmed, time.Local); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func costTimeForAgg(agg logCostAgg, fallback int64) int64 {
	if agg.PriceWindowStartUnix > 0 {
		return agg.PriceWindowStartUnix
	}
	if ts := segmentUnix(agg.PriceWindowStart); ts > 0 {
		return ts
	}
	if ts := segmentUnix(agg.SegmentStart); ts > 0 {
		return ts
	}
	return fallback
}

// buildGrossMarginReport 把「渠道 × 模型 × 用户 × 折扣 × 分组倍率」聚合桶
// 还原成三个视图与汇总。实时查询和月度读表共用这一段，保证两种口径完全一致。
func buildGrossMarginReport(filter GrossMarginFilter, aggs []logCostAgg) *GrossMarginReport {
	dimension := filter.Dimension
	switch dimension {
	case GrossMarginDimensionChannel, GrossMarginDimensionChannelUser, GrossMarginDimensionUser:
	default:
		dimension = GrossMarginDimensionChannelUser
	}
	var channelRows []struct {
		Id   int
		Name string
	}
	_ = model.DB.Table("channels").Select("id, name").Scan(&channelRows).Error
	channelNames := make(map[int]string, len(channelRows))
	for _, row := range channelRows {
		channelNames[row.Id] = row.Name
	}
	// 备注是展示信息，单独查一次，避免影响渠道名这条主查询；
	// 测试库没有 remark 列时只是拿不到备注，不影响报表聚合。
	var channelRemarkRows []struct {
		Id     int
		Remark *string
	}
	_ = model.DB.Table("channels").Select("id, remark").Scan(&channelRemarkRows).Error
	channelRemarks := make(map[int]string, len(channelRemarkRows))
	for _, row := range channelRemarkRows {
		if row.Remark != nil {
			channelRemarks[row.Id] = strings.TrimSpace(*row.Remark)
		}
	}

	var userRows []struct {
		Id       int
		Username string
	}
	_ = model.DB.Table("users").Select("id, username").Scan(&userRows).Error
	userNames := make(map[int]string, len(userRows))
	for _, row := range userRows {
		userNames[row.Id] = row.Username
	}
	var userRemarkRows []struct {
		Id     int
		Remark string
	}
	_ = model.DB.Table("users").Select("id, remark").Scan(&userRemarkRows).Error
	userRemarks := make(map[int]string, len(userRemarkRows))
	for _, row := range userRemarkRows {
		userRemarks[row.Id] = strings.TrimSpace(row.Remark)
	}

	// 客户折扣表很小，一次读进内存；只在日志没记折扣时（老流水）兜底用。
	discountRows, _ := model.ListEnabledUserModelDiscounts()
	discountByUser := make(map[int]map[string]float64, len(discountRows))
	for _, row := range discountRows {
		if discountByUser[row.UserId] == nil {
			discountByUser[row.UserId] = make(map[string]float64)
		}
		discountByUser[row.UserId][row.ModelName] = row.DiscountRatio
	}
	configuredDiscount := func(userId int, modelName string) (float64, bool) {
		m := discountByUser[userId]
		if m == nil {
			return 1, false
		}
		if ratio, ok := m[modelName]; ok {
			return ratio, true
		}
		if ratio, ok := m[model.ChannelCostWildcard]; ok {
			return ratio, true
		}
		return 1, false
	}

	// 进价配置和历史版本一次全部读进来；避免每个聚合桶都回查一次数据库。
	costRows, _ := model.GetChannelModelCosts(0)
	costHistories, _ := model.ListAllChannelModelCostHistories()
	costVersions := newChannelCostVersionIndex(costRows, costHistories)
	costFallbackAt := filter.End - 1
	if costFallbackAt <= 0 {
		costFallbackAt = time.Now().Unix()
	}

	detail := make(map[string]*marginAcc)
	channelView := make(map[string]*marginAcc)
	userView := make(map[string]*marginAcc)
	missingByChannelModel := make(map[string]bool)

	accFor := func(target map[string]*marginAcc, key string, newAcc func() *marginAcc) *marginAcc {
		acc, ok := target[key]
		if !ok {
			acc = newAcc()
			target[key] = acc
		}
		return acc
	}

	for _, agg := range aggs {
		// 日志里的折扣是历史事实；月度表读出来的折扣也是当时日志的事实，
		// 即使等于 1 也不能再拿今天配置的客户折扣去改写历史。
		// 只有实时查询里日志确实没有折扣字段时才允许按当前配置兜底。
		discount := agg.DiscountRatio
		if discount <= 0 {
			discount = 1
		}
		if discount == 1 && !agg.DiscountAuthoritative {
			if ratio, ok := configuredDiscount(agg.UserId, agg.ModelName); ok {
				discount = ratio
			}
		}
		groupRatio := agg.GroupRatio
		if groupRatio <= 0 {
			groupRatio = 1
		}
		agg.DiscountRatio = discount
		agg.GroupRatio = groupRatio

		// 用该行所属的进价窗口起点选版本；老月度数据没有窗口时用区间起点，实时报表用区间末。
		costCfg, hasCfg := costVersions.at(agg.ChannelId, agg.ModelName, costTimeForAgg(agg, costFallbackAt))
		cost, computed := int64(0), false
		if hasCfg {
			cost, computed = costForAgg(costCfg, agg)
		}
		cmKey := marginKey(agg.ChannelId, agg.ModelName)
		if !computed {
			missingByChannelModel[cmKey] = true
		}

		// 官方原价和客户出价折扣按同一份原价加权：出价折扣口径只取客户折扣，不含分组倍率。
		listQuota := listQuotaForAgg(agg)
		apply := func(acc *marginAcc) {
			acc.Requests += agg.Requests
			acc.PromptTokens += agg.PromptTokens
			acc.CompletionTokens += agg.CompletionTokens
			acc.RevenueQuota += agg.RevenueQuota
			acc.ListQuota += listQuota
			acc.BidDiscountWeight += listQuota * discount
			if hasCfg {
				acc.CostMode = costCfg.CostMode
				acc.CostRatio = costCfg.CostRatio
				if acc.CostRemark == "" {
					acc.CostRemark = costCfg.Remark
				}
			}
			if computed {
				acc.CostQuota += cost
			} else {
				acc.Missing = true
			}
		}

		apply(accFor(detail, marginKey(agg.ChannelId, agg.ModelName, agg.UserId, agg.SegmentStart, agg.SegmentEnd, agg.PriceWindowStart), func() *marginAcc {
			return &marginAcc{
				ChannelId:        agg.ChannelId,
				ChannelName:      channelNames[agg.ChannelId],
				ChannelRemark:    channelRemarks[agg.ChannelId],
				UserId:           agg.UserId,
				Username:         userNames[agg.UserId],
				UserRemark:       userRemarks[agg.UserId],
				ModelName:        agg.ModelName,
				SegmentStart:     agg.SegmentStart,
				SegmentEnd:       agg.SegmentEnd,
				PriceWindowStart: agg.PriceWindowStart,
			}
		}))
		apply(accFor(channelView, marginKey(agg.ChannelId, agg.ModelName, agg.SegmentStart, agg.SegmentEnd, agg.PriceWindowStart), func() *marginAcc {
			return &marginAcc{
				ChannelId:        agg.ChannelId,
				ChannelName:      channelNames[agg.ChannelId],
				ChannelRemark:    channelRemarks[agg.ChannelId],
				ModelName:        agg.ModelName,
				SegmentStart:     agg.SegmentStart,
				SegmentEnd:       agg.SegmentEnd,
				PriceWindowStart: agg.PriceWindowStart,
			}
		}))
		apply(accFor(userView, marginKey(agg.UserId, agg.ModelName, agg.SegmentStart, agg.SegmentEnd, agg.PriceWindowStart), func() *marginAcc {
			return &marginAcc{
				UserId:           agg.UserId,
				Username:         userNames[agg.UserId],
				UserRemark:       userRemarks[agg.UserId],
				ModelName:        agg.ModelName,
				SegmentStart:     agg.SegmentStart,
				SegmentEnd:       agg.SegmentEnd,
				PriceWindowStart: agg.PriceWindowStart,
			}
		}))
	}

	pick := func(target map[string]*marginAcc) []*marginAcc {
		list := make([]*marginAcc, 0, len(target))
		for _, acc := range target {
			list = append(list, acc)
		}
		return list
	}
	selected := pick(detail)
	switch dimension {
	case GrossMarginDimensionChannel:
		selected = pick(channelView)
	case GrossMarginDimensionUser:
		selected = pick(userView)
	}

	userEcho := filter.UserId
	if len(filter.UserIds) > 0 {
		userEcho = filter.UserIds[0]
	}
	report := &GrossMarginReport{
		Start:     filter.Start,
		End:       filter.End,
		Dimension: dimension,
		ChannelId: filter.ChannelId,
		UserId:    userEcho,
	}
	for _, acc := range selected {
		row := acc.toRow()
		report.TotalRevenueQuota += row.RevenueQuota
		report.TotalListQuota += row.ListQuota
		if row.HasCost {
			report.CoveredRevenueQuota += row.RevenueQuota
			report.TotalCostQuota += row.CostQuota
			report.TotalGrossQuota += row.GrossQuota
		}
		report.Items = append(report.Items, row)
	}
	// 整体折扣按「实收 / 官方原价」算，不受各行列的混合折扣影响。
	if report.TotalListQuota > 0 {
		report.TotalDiscountRatio = float64(report.TotalRevenueQuota) / float64(report.TotalListQuota)
	}
	// 毛利率只在配了成本的范围内有意义，否则未覆盖的模型会把分母撑大。
	if report.CoveredRevenueQuota > 0 {
		report.TotalMarginRate = float64(report.TotalGrossQuota) / float64(report.CoveredRevenueQuota)
	}
	sort.Slice(report.Items, func(i, j int) bool {
		if report.Items[i].RevenueQuota != report.Items[j].RevenueQuota {
			return report.Items[i].RevenueQuota > report.Items[j].RevenueQuota
		}
		if report.Items[i].ChannelId != report.Items[j].ChannelId {
			return report.Items[i].ChannelId < report.Items[j].ChannelId
		}
		if report.Items[i].UserId != report.Items[j].UserId {
			return report.Items[i].UserId < report.Items[j].UserId
		}
		if report.Items[i].ModelName != report.Items[j].ModelName {
			return report.Items[i].ModelName < report.Items[j].ModelName
		}
		return report.Items[i].SegmentStart < report.Items[j].SegmentStart
	})

	uncoveredSet := make(map[string]bool)
	for _, agg := range aggs {
		if missingByChannelModel[marginKey(agg.ChannelId, agg.ModelName)] {
			uncoveredSet[agg.ModelName] = true
		}
	}
	for name := range uncoveredSet {
		report.UncoveredModels = append(report.UncoveredModels, name)
	}
	sort.Strings(report.UncoveredModels)

	return report
}

// normalizeSegmentValue 把时间段列统一成「2006-01-02 15:04」的可读字符串。
//
// 这一列在不同部署里可能是 BIGINT（unix 秒）也可能是 DATETIME，
// 读出来一律是字符串，所以按内容判断：纯数字当时戳，其余按常见时间格式解析。
// 解析不出来就原样截断返回，宁可显示得丑一点，也不要把数据吞掉。
func normalizeSegmentValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "0000-00-00") {
		return ""
	}
	if sec, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if sec <= 0 {
			return ""
		}
		return time.Unix(sec, 0).In(time.Local).Format("2006-01-02 15:04")
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04",
	} {
		if t, err := time.ParseInLocation(layout, trimmed, time.Local); err == nil {
			return t.Format("2006-01-02 15:04")
		}
	}
	if len(trimmed) >= 16 {
		return trimmed[:16]
	}
	return trimmed
}
