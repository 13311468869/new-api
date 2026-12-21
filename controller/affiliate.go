package controller

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// GetAffiliateCustomers 返回当前用户推荐注册的客户列表及其本月消费概况。
func GetAffiliateCustomers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	month := c.Query("month")
	customers, total, err := service.GetAffiliateCustomers(c.GetInt("id"), month, pageInfo.GetPage(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(customers)
	common.ApiSuccess(c, pageInfo)
}

// GetAffiliateCustomerUsage 返回单个客户的当月分模型消费。
func GetAffiliateCustomerUsage(c *gin.Context) {
	customerId, err := strconv.Atoi(c.Param("id"))
	if err != nil || customerId <= 0 {
		common.ApiErrorMsg(c, "客户 ID 不合法")
		return
	}
	month := c.Query("month")
	rows, err := service.GetAffiliateCustomerUsage(c.GetInt("id"), customerId, month)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

// GetAffiliateSummary 返回当前用户名下全部客户的当月汇总（客户数、有消费客户数、请求、消费）。
func GetAffiliateSummary(c *gin.Context) {
	month := c.Query("month")
	summary, err := service.GetAffiliateSummary(c.GetInt("id"), month)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summary)
}

// UpdateAffiliateCustomerLowBalanceReminder 设置某个客户的余额不足邮件提醒阈值。
func UpdateAffiliateCustomerLowBalanceReminder(c *gin.Context) {
	customerId, err := strconv.Atoi(c.Param("id"))
	if err != nil || customerId <= 0 {
		common.ApiErrorMsg(c, "客户 ID 不合法")
		return
	}
	var req struct {
		Enabled   bool    `json:"enabled"`
		Threshold float64 `json:"threshold"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "参数不合法")
		return
	}
	if err := service.SetAffiliateCustomerLowBalanceReminder(c.GetInt("id"), customerId, req.Enabled, req.Threshold); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// GetAffiliateCustomerDiscounts 返回单个客户的折扣配置明细（只读，含停用项）。
func GetAffiliateCustomerDiscounts(c *gin.Context) {
	customerId, err := strconv.Atoi(c.Param("id"))
	if err != nil || customerId <= 0 {
		common.ApiErrorMsg(c, "客户 ID 不合法")
		return
	}
	rows, err := service.GetAffiliateCustomerDiscounts(c.GetInt("id"), customerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}
