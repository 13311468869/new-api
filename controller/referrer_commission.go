package controller

import (
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// AdminListReferrerCommissionConfigs 返回推荐人管理列表。
// 只列出「有被推荐客户」的用户；没有单独配置的推荐人展示默认费率。
func AdminListReferrerCommissionConfigs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := strings.TrimSpace(c.Query("keyword"))
	rows, total, err := model.ListReferrerCommissionSummaries(
		keyword,
		pageInfo.GetStartIdx(),
		pageInfo.GetPageSize(),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}

// AdminUpdateReferrerCommissionConfig 新增或更新某个推荐人的税费/提成。
// 费率按小数保存：25% 传 0.25，6.9% 传 0.069。
func AdminUpdateReferrerCommissionConfig(c *gin.Context) {
	var req struct {
		ReferrerId     int     `json:"referrer_id"`
		TaxRate        float64 `json:"tax_rate"`
		CommissionRate float64 `json:"commission_rate"`
		Remark         string  `json:"remark"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.ReferrerId <= 0 {
		common.ApiErrorMsg(c, "推荐人 ID 无效")
		return
	}
	if math.IsNaN(req.TaxRate) || math.IsInf(req.TaxRate, 0) ||
		req.TaxRate < 0 || req.TaxRate > 1 {
		common.ApiErrorMsg(c, "税费点数必须在 0% 到 100% 之间")
		return
	}
	if math.IsNaN(req.CommissionRate) || math.IsInf(req.CommissionRate, 0) ||
		req.CommissionRate < 0 || req.CommissionRate > 1 {
		common.ApiErrorMsg(c, "提成比例必须在 0% 到 100% 之间")
		return
	}

	var count int64
	if err := model.DB.Model(&model.User{}).
		Where("id = ?", req.ReferrerId).
		Count(&count).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if count == 0 {
		common.ApiErrorMsg(c, "推荐人不存在")
		return
	}

	remark := strings.TrimSpace(req.Remark)
	if len([]rune(remark)) > 255 {
		remark = string([]rune(remark)[:255])
	}
	row := &model.ReferrerCommissionConfig{
		ReferrerId:     req.ReferrerId,
		TaxRate:        req.TaxRate,
		CommissionRate: req.CommissionRate,
		Remark:         remark,
	}
	if err := model.UpsertReferrerCommissionConfig(row); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"referrer_id":     row.ReferrerId,
		"tax_rate":        row.TaxRate,
		"commission_rate": row.CommissionRate,
		"remark":          row.Remark,
	})
}

// 保留一个只读单条接口，方便管理员刷新后回查；页面主要用列表接口。
func AdminGetReferrerCommissionConfig(c *gin.Context) {
	referrerId, err := strconv.Atoi(c.Param("id"))
	if err != nil || referrerId <= 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "推荐人 ID 无效"})
		return
	}
	cfg, err := model.GetReferrerCommissionConfig(referrerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if cfg == nil {
		common.ApiSuccess(c, gin.H{
			"referrer_id":     referrerId,
			"tax_rate":        model.DefaultReferrerCommissionTaxRate,
			"commission_rate": model.DefaultReferrerCommissionRate,
			"remark":          "",
			"configured":      false,
		})
		return
	}
	common.ApiSuccess(c, gin.H{
		"referrer_id":     cfg.ReferrerId,
		"tax_rate":        cfg.TaxRate,
		"commission_rate": cfg.CommissionRate,
		"remark":          cfg.Remark,
		"configured":      true,
		"updated_at":      cfg.UpdatedAt,
	})
}
