package controller

import (
	"errors"
	"strconv"
	"time"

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
	common.ApiSuccess(c, nil)
}

// GetGrossMarginReport 只读聚合消费日志，输出渠道 × 模型维度的收入、成本、毛利。
// 支持 start/end（Unix 秒），未传时默认最近 7 天；另可用 days 指定天数。
func GetGrossMarginReport(c *gin.Context) {
	now := time.Now().Unix()
	end := now
	start := now - 7*24*3600
	if days, err := strconv.Atoi(c.Query("days")); err == nil && days > 0 && days <= 365 {
		start = now - int64(days)*24*3600
	}
	if v, err := strconv.ParseInt(c.Query("start"), 10, 64); err == nil && v > 0 {
		start = v
	}
	if v, err := strconv.ParseInt(c.Query("end"), 10, 64); err == nil && v > 0 {
		end = v
	}
	if start >= end {
		common.ApiError(c, errors.New("时间范围无效"))
		return
	}
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	report, err := service.GetGrossMarginReport(start, end, channelId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}
