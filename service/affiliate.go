package service

import (
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// AffiliateCustomer 是一行「我的客户」：被当前用户推荐注册的下线，附带本月消费概况。
type AffiliateCustomer struct {
	UserId        int    `json:"user_id"`
	Username      string `json:"username"`
	DisplayName   string `json:"display_name"`
	Quota         int    `json:"quota"`
	Status        int    `json:"status"`
	CreatedAt     int64  `json:"created_at"`
	MonthRequests int64  `json:"month_requests"`
	MonthQuota    int64  `json:"month_quota"`
	// 本月毛利与推荐人提成：提成 = 毛利 × 25% × (1 - 6.9%)。
	// 只统计已配置进价的模型；未配置进价的模型不计入毛利，也不计提成。
	MonthGrossQuota      int64 `json:"month_gross_quota"`
	MonthCommissionQuota int64 `json:"month_commission_quota"`
	LastActiveAt         int64 `json:"last_active_at"`

	// 折扣概况：该客户启用中的折扣条数与最低倍率（0 表示没有任何折扣）。
	DiscountCount    int64   `json:"discount_count"`
	MinDiscountRatio float64 `json:"min_discount_ratio"`

	// 余额不足邮件提醒：阈值以 quota 为单位，0 表示未启用。
	LowBalanceReminderThreshold  int64 `json:"low_balance_reminder_threshold"`
	LowBalanceReminderLastSentAt int64 `json:"low_balance_reminder_last_sent_at"`
}

// AffiliateModelUsage 是一个客户在某个模型上的当月消费。
type AffiliateModelUsage struct {
	ModelName        string `json:"model_name"`
	Requests         int64  `json:"requests"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
}

type customerDiscountAggRow struct {
	UserId int
	Count  int64
	Min    float64
}

// 推荐人提成口径：毛利 × 25% × (1 - 6.9%)。
// 25% 是提成比例，6.9% 是税费成本；改比例时前后端提示会跟着变。
const (
	AffiliateCommissionRate    = 0.25
	AffiliateCommissionTaxRate = 0.069
)

func AffiliateCommissionQuota(grossQuota int64) int64 {
	if grossQuota <= 0 {
		return 0
	}
	return int64(math.Round(float64(grossQuota) * AffiliateCommissionRate * (1 - AffiliateCommissionTaxRate)))
}

// affiliateGrossByUser 汇总指定月份、指定客户各自的毛利。
// 已跑批的月份读 channel_margin_monthly；当月或还没跑批的月份现场扫消费日志，
// 保证「我的客户」当月提成不会因为月底才跑批而一直是 0。
func affiliateGrossByUser(month string, userIds []int) (map[int]int64, error) {
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, err
	}
	var report *GrossMarginReport
	meta, _ := model.GetChannelMarginMonthlyMeta(month)
	if meta != nil && meta.Status == model.ChannelMarginMonthlyStatusSucceeded {
		report, err = GetMonthlyMarginReport(month, GrossMarginDimensionUser, 0, userIds, nil)
	} else {
		report, err = GetGrossMarginReportWithFilter(GrossMarginFilter{
			Start:     start,
			End:       end,
			UserIds:   userIds,
			Dimension: GrossMarginDimensionUser,
		})
	}
	if err != nil {
		return nil, err
	}
	grossByUser := make(map[int]int64, len(userIds))
	for _, row := range report.Items {
		if row.UserId > 0 && row.GrossQuota > 0 {
			grossByUser[row.UserId] += row.GrossQuota
		}
	}
	return grossByUser, nil
}

type customerAggRow struct {
	UserId     int
	Requests   int64
	Quota      int64
	LastActive int64
}

// GetAffiliateCustomers 返回 inviterId 名下的客户列表（按注册时间倒序分页），
// 并附带所选月份（默认当月）的请求数与消费额度。只做只读聚合，不影响转发链路。
func GetAffiliateCustomers(inviterId int, month string, page, pageSize int) ([]AffiliateCustomer, int64, error) {
	if inviterId <= 0 {
		return nil, 0, fmt.Errorf("invalid inviter")
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	if month == "" {
		month = MonthKey(time.Now())
	}
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, 0, err
	}

	var total int64
	if err := model.DB.Model(&model.User{}).Where("inviter_id = ?", inviterId).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var customers []AffiliateCustomer
	err = model.DB.Model(&model.User{}).
		Select("id as user_id, username, IFNULL(display_name,'') as display_name, quota, status, created_at, low_balance_reminder_threshold, low_balance_reminder_last_sent_at").
		Where("inviter_id = ?", inviterId).
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&customers).Error
	if err != nil {
		return nil, 0, err
	}
	if len(customers) == 0 {
		return customers, total, nil
	}

	ids := make([]int, 0, len(customers))
	for _, c := range customers {
		ids = append(ids, c.UserId)
	}
	var aggs []customerAggRow
	err = model.LOG_DB.Table("logs").
		Select("user_id, COUNT(*) as requests, COALESCE(SUM(quota),0) as quota, MAX(created_at) as last_active").
		Where("user_id IN ?", ids).
		Where("type = ?", model.LogTypeConsume).
		Where("created_at >= ? AND created_at < ?", start, end).
		Group("user_id").
		Scan(&aggs).Error
	if err != nil {
		return nil, 0, err
	}
	aggByUser := make(map[int]customerAggRow, len(aggs))
	for _, a := range aggs {
		aggByUser[a.UserId] = a
	}
	var discountAggs []customerDiscountAggRow
	err = model.DB.Table("user_model_discounts").
		Select("user_id, COUNT(*) as count, MIN(discount_ratio) as min").
		Where("user_id IN ?", ids).
		Where("enabled = ?", true).
		Group("user_id").
		Scan(&discountAggs).Error
	if err != nil {
		return nil, 0, err
	}
	for _, d := range discountAggs {
		for i := range customers {
			if customers[i].UserId == d.UserId {
				customers[i].DiscountCount = d.Count
				customers[i].MinDiscountRatio = d.Min
			}
		}
	}
	for i := range customers {
		if a, ok := aggByUser[customers[i].UserId]; ok {
			customers[i].MonthRequests = a.Requests
			customers[i].MonthQuota = a.Quota
			customers[i].LastActiveAt = a.LastActive
		}
	}
	grossByUser, err := affiliateGrossByUser(month, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range customers {
		gross := grossByUser[customers[i].UserId]
		customers[i].MonthGrossQuota = gross
		customers[i].MonthCommissionQuota = AffiliateCommissionQuota(gross)
	}
	return customers, total, nil
}

// GetAffiliateCustomerUsage 返回某个客户的当月分模型消费。会先校验该客户
// 确实由 inviterId 推荐，避免越权查看他人数据。
func GetAffiliateCustomerUsage(inviterId, customerId int, month string) ([]AffiliateModelUsage, error) {
	if inviterId <= 0 || customerId <= 0 {
		return nil, fmt.Errorf("invalid customer")
	}
	var count int64
	if err := model.DB.Model(&model.User{}).
		Where("id = ? AND inviter_id = ?", customerId, inviterId).
		Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("该用户不在你的客户列表中")
	}
	if month == "" {
		month = MonthKey(time.Now())
	}
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, err
	}

	var rows []AffiliateModelUsage
	err = model.LOG_DB.Table("logs").
		Select("model_name, COUNT(*) as requests, COALESCE(SUM(quota),0) as quota, COALESCE(SUM(prompt_tokens),0) as prompt_tokens, COALESCE(SUM(completion_tokens),0) as completion_tokens").
		Where("user_id = ?", customerId).
		Where("type = ?", model.LogTypeConsume).
		Where("created_at >= ? AND created_at < ?", start, end).
		Group("model_name").
		Order("quota DESC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// AffiliateSummary 是「我的客户」页头的全量汇总：推荐人名下所有客户（不限当前页）。
type AffiliateSummary struct {
	TotalCustomers       int64   `json:"total_customers"`
	ActiveCustomers      int64   `json:"active_customers"`
	MonthRequests        int64   `json:"month_requests"`
	MonthQuota           int64   `json:"month_quota"`
	MonthGrossQuota      int64   `json:"month_gross_quota"`
	MonthCommissionQuota int64   `json:"month_commission_quota"`
	CommissionRate       float64 `json:"commission_rate"`
	CommissionTaxRate    float64 `json:"commission_tax_rate"`
}

// GetAffiliateSummary 汇总 inviterId 名下全部客户的当月请求与消费，供页面头部展示，
// 避免只统计当前分页造成的口径偏差。
func GetAffiliateSummary(inviterId int, month string) (*AffiliateSummary, error) {
	if inviterId <= 0 {
		return nil, fmt.Errorf("invalid inviter")
	}
	if month == "" {
		month = MonthKey(time.Now())
	}
	start, end, err := MonthRange(month)
	if err != nil {
		return nil, err
	}

	summary := &AffiliateSummary{
		CommissionRate:    AffiliateCommissionRate,
		CommissionTaxRate: AffiliateCommissionTaxRate,
	}
	if err := model.DB.Model(&model.User{}).
		Where("inviter_id = ?", inviterId).
		Count(&summary.TotalCustomers).Error; err != nil {
		return nil, err
	}
	if summary.TotalCustomers == 0 {
		return summary, nil
	}

	var ids []int
	if err := model.DB.Model(&model.User{}).
		Where("inviter_id = ?", inviterId).
		Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return summary, nil
	}

	var row struct {
		Active   int64
		Requests int64
		Quota    int64
	}
	err = model.LOG_DB.Table("logs").
		Select("COUNT(DISTINCT user_id) as active, COUNT(*) as requests, COALESCE(SUM(quota),0) as quota").
		Where("user_id IN ?", ids).
		Where("type = ?", model.LogTypeConsume).
		Where("created_at >= ? AND created_at < ?", start, end).
		Scan(&row).Error
	if err != nil {
		return nil, err
	}
	summary.ActiveCustomers = row.Active
	summary.MonthRequests = row.Requests
	summary.MonthQuota = row.Quota
	grossByUser, err := affiliateGrossByUser(month, ids)
	if err != nil {
		return nil, err
	}
	var totalGross int64
	for _, gross := range grossByUser {
		if gross > 0 {
			totalGross += gross
		}
	}
	summary.MonthGrossQuota = totalGross
	summary.MonthCommissionQuota = AffiliateCommissionQuota(totalGross)
	return summary, nil
}

// SetAffiliateCustomerLowBalanceReminder 设置某个客户（被推荐人）的余额不足邮件提醒阈值。
// thresholdYuan 为展示金额（元），内部按 QuotaPerUnit 换算成 quota 存储；enabled=false 时清零关闭。
func SetAffiliateCustomerLowBalanceReminder(inviterId, customerId int, enabled bool, thresholdYuan float64) error {
	if inviterId <= 0 || customerId <= 0 {
		return fmt.Errorf("invalid customer")
	}

	var count int64
	if err := model.DB.Model(&model.User{}).
		Where("id = ? AND inviter_id = ?", customerId, inviterId).
		Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("该用户不在你的客户列表中")
	}

	var thresholdQuota int64
	if enabled {
		if math.IsNaN(thresholdYuan) || math.IsInf(thresholdYuan, 0) || thresholdYuan <= 0 {
			return fmt.Errorf("提醒阈值必须大于 0")
		}
		if thresholdYuan > 1000000 {
			return fmt.Errorf("提醒阈值过大")
		}
		thresholdQuota = int64(math.Round(thresholdYuan * common.QuotaPerUnit))
		if thresholdQuota <= 0 {
			return fmt.Errorf("提醒阈值必须大于 0")
		}
	}

	return model.DB.Model(&model.User{}).
		Where("id = ? AND inviter_id = ?", customerId, inviterId).
		Update("low_balance_reminder_threshold", thresholdQuota).Error
}

// GetAffiliateCustomerDiscounts 返回某个客户的折扣配置明细（含停用项与指定渠道），
// 会先校验该客户确实由 inviterId 推荐，避免越权查看他人定价。
func GetAffiliateCustomerDiscounts(inviterId, customerId int) ([]model.UserModelDiscountOverviewRow, error) {
	if inviterId <= 0 || customerId <= 0 {
		return nil, fmt.Errorf("invalid customer")
	}
	var count int64
	if err := model.DB.Model(&model.User{}).
		Where("id = ? AND inviter_id = ?", customerId, inviterId).
		Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("该用户不在你的客户列表中")
	}
	return model.ListUserModelDiscountOverviewByUser(customerId)
}
