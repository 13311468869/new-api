package controller

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// GetChannelModelCosts 返回渠道 × 模型的进价配置。
func GetChannelModelCosts(c *gin.Context) {
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	items, err := model.GetChannelModelCosts(channelId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if items == nil {
		items = []model.ChannelModelCost{}
	}
	common.ApiSuccess(c, items)
}

// UpsertChannelModelCost 新增或更新一条渠道 × 模型进价。
func UpsertChannelModelCost(c *gin.Context) {
	var req model.ChannelModelCost
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.UpsertChannelModelCost(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	service.InvalidateGrossMarginCache()
	common.ApiSuccess(c, req)
}

// DeleteChannelModelCost 删除一条进价配置，参数走 query，model_name 支持 * 通配。
func DeleteChannelModelCost(c *gin.Context) {
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	modelName := c.Query("model_name")
	if err := model.DeleteChannelModelCost(channelId, modelName); err != nil {
		common.ApiError(c, err)
		return
	}
	service.InvalidateGrossMarginCache()
	common.ApiSuccess(c, nil)
}

// GetGrossMarginReport 读取某个月的毛利报表（自然月口径）。
// 数据来自月度跑批结果 channel_margin_monthly，不再现场扫日志库。
// month 为空默认上一个月；dimension 支持 channel / channel_user（默认） / user。
func GetGrossMarginReport(c *gin.Context) {
	month := c.Query("month")
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	userId, _ := strconv.Atoi(c.Query("user_id"))
	dimension := c.DefaultQuery("dimension", service.GrossMarginDimensionChannelUser)
	report, err := service.GetMonthlyMarginReport(month, dimension, channelId, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}

// GetGrossMarginMonths 返回已有跑批记录的月份列表，供前端月份下拉使用。
func GetGrossMarginMonths(c *gin.Context) {
	metas, err := model.ListChannelMarginMonthlyMetas(24)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, metas)
}

// RecomputeGrossMarginMonth 手动重算某个月的毛利明细。
// 只是把一次跑批排进系统任务队列，真正的聚合在后台慢慢跑。
func RecomputeGrossMarginMonth(c *gin.Context) {
	month := c.Query("month")
	if month == "" {
		var req struct {
			Month string `json:"month"`
		}
		_ = c.ShouldBindJSON(&req)
		month = req.Month
	}
	month = strings.TrimSpace(month)
	if _, _, err := service.MonthRange(month); err != nil {
		common.ApiError(c, err)
		return
	}
	task, queued, err := service.EnqueueSystemTask(model.SystemTaskTypeChannelMargin, map[string]string{"month": month})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !queued {
		common.ApiError(c, errors.New("已有跑批任务在执行，请等它跑完再重算"))
		return
	}
	common.ApiSuccess(c, map[string]any{
		"month":     month,
		"queued":    queued,
		"task_id":   task.ID,
		"task_type": model.SystemTaskTypeChannelMargin,
	})
}
