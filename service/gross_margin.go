package service

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

var (
	reExprInputPrice  = regexp.MustCompile(`(?:^|[^A-Za-z_])p\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reExprOutputPrice = regexp.MustCompile(`(?:^|[^A-Za-z_])c\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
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

// GrossMarginRow 是「渠道 × 模型」维度的毛利明细。
type GrossMarginRow struct {
	ChannelId        int     `json:"channel_id"`
	ChannelName      string  `json:"channel_name"`
	ModelName        string  `json:"model_name"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	RevenueQuota     int64   `json:"revenue_quota"`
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
	Items               []GrossMarginRow `json:"items"`
	TotalRevenueQuota   int64            `json:"total_revenue_quota"`
	CoveredRevenueQuota int64            `json:"covered_revenue_quota"`
	TotalCostQuota      int64            `json:"total_cost_quota"`
	TotalGrossQuota     int64            `json:"total_gross_quota"`
	TotalMarginRate     float64          `json:"total_margin_rate"`
	UncoveredModels     []string         `json:"uncovered_models"`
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

type logCostAgg struct {
	ChannelId        int    `json:"channel_id"`
	ModelName        string `json:"model_name"`
	UserId           int    `json:"user_id"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	RevenueQuota     int64  `json:"revenue_quota"`
}

// costForAgg 计算一条「渠道 × 模型 × 用户」聚合记录的上游成本。
//
// ratio 模式优先用实收反推：quota 已包含缓存命中折扣等真实消耗结构，
// 用 quota ÷ 客户折扣得到「我们卖给客户的原价」，再乘进价折扣，比把
// prompt_tokens 全价计算准得多（kimi 这类缓存折扣大的模型尤其明显）。
// 免费用户或零收入请求无法反推时，退回 token 全价口径。
func costForAgg(cfg *model.ChannelModelCost, agg logCostAgg, customerRatio float64) (int64, bool) {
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
		if agg.RevenueQuota > 0 && customerRatio > 0 {
			return int64(math.Round(float64(agg.RevenueQuota) / customerRatio * cfg.CostRatio)), true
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

func grossMarginKey(channelId int, modelName string) string {
	return fmt.Sprintf("%d\x00%s", channelId, modelName)
}

// GetGrossMarginReport 只读聚合消费日志，不触碰 relay 计费链路。
func GetGrossMarginReport(start, end int64, channelId int) (*GrossMarginReport, error) {
	var aggs []logCostAgg
	query := model.DB.Model(&model.Log{}).
		Select("channel_id, model_name, user_id, COUNT(*) as requests, SUM(prompt_tokens) as prompt_tokens, SUM(completion_tokens) as completion_tokens, SUM(quota) as revenue_quota").
		Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, start, end)
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	if err := query.Group("channel_id, model_name, user_id").Scan(&aggs).Error; err != nil {
		return nil, err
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

	// 客户折扣表很小，一次读进内存；先精确匹配模型，再回退 * 通配。
	discountRows, _ := model.ListEnabledUserModelDiscounts()
	discountByUser := make(map[int]map[string]float64, len(discountRows))
	for _, row := range discountRows {
		if discountByUser[row.UserId] == nil {
			discountByUser[row.UserId] = make(map[string]float64)
		}
		discountByUser[row.UserId][row.ModelName] = row.DiscountRatio
	}
	customerRatioFor := func(userId int, modelName string) float64 {
		m := discountByUser[userId]
		if m == nil {
			return 1
		}
		if ratio, ok := m[modelName]; ok {
			return ratio
		}
		if ratio, ok := m[model.ChannelCostWildcard]; ok {
			return ratio
		}
		return 1
	}

	report := &GrossMarginReport{Start: start, End: end}
	rowIndex := make(map[string]int, len(aggs))
	missing := make(map[string]bool)
	for _, agg := range aggs {
		key := grossMarginKey(agg.ChannelId, agg.ModelName)
		i, ok := rowIndex[key]
		if !ok {
			report.Items = append(report.Items, GrossMarginRow{
				ChannelId:   agg.ChannelId,
				ChannelName: channelNames[agg.ChannelId],
				ModelName:   agg.ModelName,
			})
			i = len(report.Items) - 1
			rowIndex[key] = i
		}
		row := &report.Items[i]
		row.Requests += agg.Requests
		row.PromptTokens += agg.PromptTokens
		row.CompletionTokens += agg.CompletionTokens
		row.RevenueQuota += agg.RevenueQuota

		costCfg, hasCfg := model.GetChannelModelCostFor(agg.ChannelId, agg.ModelName)
		if !hasCfg {
			missing[key] = true
			continue
		}
		row.CostMode = costCfg.CostMode
		row.CostRatio = costCfg.CostRatio
		if row.CostRemark == "" {
			row.CostRemark = costCfg.Remark
		}
		cost, computed := costForAgg(costCfg, agg, customerRatioFor(agg.UserId, agg.ModelName))
		if !computed {
			missing[key] = true
			continue
		}
		row.CostQuota += cost
	}

	for i := range report.Items {
		row := &report.Items[i]
		key := grossMarginKey(row.ChannelId, row.ModelName)
		row.HasCost = !missing[key]
		if row.HasCost {
			row.GrossQuota = row.RevenueQuota - row.CostQuota
			if row.RevenueQuota > 0 {
				row.MarginRate = float64(row.GrossQuota) / float64(row.RevenueQuota)
			}
			report.TotalCostQuota += row.CostQuota
			report.TotalGrossQuota += row.GrossQuota
			report.CoveredRevenueQuota += row.RevenueQuota
		}
		report.TotalRevenueQuota += row.RevenueQuota
	}
	// 毛利率只在配了成本的范围内有意义，否则未覆盖的模型会把分母撑大。
	if report.CoveredRevenueQuota > 0 {
		report.TotalMarginRate = float64(report.TotalGrossQuota) / float64(report.CoveredRevenueQuota)
	}
	sort.Slice(report.Items, func(i, j int) bool {
		if report.Items[i].RevenueQuota != report.Items[j].RevenueQuota {
			return report.Items[i].RevenueQuota > report.Items[j].RevenueQuota
		}
		return report.Items[i].ModelName < report.Items[j].ModelName
	})
	uncoveredSet := make(map[string]bool)
	for i := range report.Items {
		row := &report.Items[i]
		if missing[grossMarginKey(row.ChannelId, row.ModelName)] {
			uncoveredSet[row.ModelName] = true
		}
	}
	for name := range uncoveredSet {
		report.UncoveredModels = append(report.UncoveredModels, name)
	}
	sort.Strings(report.UncoveredModels)
	return report, nil
}
