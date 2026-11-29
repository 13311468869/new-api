package service

import (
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
// 这样即使模型没有配置 ModelRatio，也能按「官方价 × 折扣」算进价。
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

// ComputeCostQuota 计算一条聚合记录的上游成本（quota 单位）。
// ratio 模式：成本 = 官方基准配额 × 进价折扣；基准配额 = (p*mr + c*mr*cr) × QuotaPerUnit / 1e6。
// price 模式：成本 = (p*输入单价 + c*输出单价) × QuotaPerUnit / 1e6，单价单位 $/1M tokens。
// 两种模式都只依赖 token 数与配置，不受客户折扣、时段倍率影响，口径稳定可解释。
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
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	RevenueQuota     int64  `json:"revenue_quota"`
}

// GetGrossMarginReport 只读聚合消费日志，不触碰 relay 计费链路。
func GetGrossMarginReport(start, end int64, channelId int) (*GrossMarginReport, error) {
	var aggs []logCostAgg
	query := model.DB.Model(&model.Log{}).
		Select("channel_id, model_name, COUNT(*) as requests, SUM(prompt_tokens) as prompt_tokens, SUM(completion_tokens) as completion_tokens, SUM(quota) as revenue_quota").
		Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, start, end)
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	if err := query.Group("channel_id, model_name").Scan(&aggs).Error; err != nil {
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

	report := &GrossMarginReport{Start: start, End: end}
	uncovered := make(map[string]bool)
	for _, agg := range aggs {
		row := GrossMarginRow{
			ChannelId:        agg.ChannelId,
			ChannelName:      channelNames[agg.ChannelId],
			ModelName:        agg.ModelName,
			Requests:         agg.Requests,
			PromptTokens:     agg.PromptTokens,
			CompletionTokens: agg.CompletionTokens,
			RevenueQuota:     agg.RevenueQuota,
		}
		costCfg, ok := model.GetChannelModelCostFor(agg.ChannelId, agg.ModelName)
		if ok {
			row.CostMode = costCfg.CostMode
			row.CostRatio = costCfg.CostRatio
			row.CostRemark = costCfg.Remark
			modelRatio, hasModelRatio, _ := ratio_setting.GetModelRatio(agg.ModelName)
			completionRatio := ratio_setting.GetCompletionRatio(agg.ModelName)
			costQuota, computed := ComputeCostQuota(costCfg, modelRatio, completionRatio, hasModelRatio, agg.PromptTokens, agg.CompletionTokens)
			// 表达式计费的模型（如 kimi-k3.1-pro）没有 ModelRatio，退回到从
			// billing_expr 里解析 p/c 单价，仍按「官方价 × 进价折扣」计算。
			if !computed && costCfg.CostMode == model.ChannelCostModeRatio {
				if expr, ok := billing_setting.GetBillingExpr(agg.ModelName); ok {
					if inPrice, outPrice, parsed := parseExprUnitPrices(expr); parsed {
						value := (float64(agg.PromptTokens)*inPrice + float64(agg.CompletionTokens)*outPrice) * common.QuotaPerUnit / 1e6 * costCfg.CostRatio
						costQuota = int64(math.Round(value))
						computed = true
					}
				}
			}
			if computed {
				row.CostQuota = costQuota
				row.GrossQuota = row.RevenueQuota - row.CostQuota
				if row.RevenueQuota > 0 {
					row.MarginRate = float64(row.GrossQuota) / float64(row.RevenueQuota)
				}
				row.HasCost = true
			}
		}
		if !row.HasCost {
			uncovered[agg.ModelName] = true
		}
		report.TotalRevenueQuota += row.RevenueQuota
		report.TotalCostQuota += row.CostQuota
		report.TotalGrossQuota += row.GrossQuota
		if row.HasCost {
			report.CoveredRevenueQuota += row.RevenueQuota
		}
		report.Items = append(report.Items, row)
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
	for name := range uncovered {
		report.UncoveredModels = append(report.UncoveredModels, name)
	}
	sort.Strings(report.UncoveredModels)
	return report, nil
}
