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
// user_ids 传逗号分隔的用户 ID（多选筛选，兼容旧的单个 user_id）；
// exclude_user_ids 传逗号分隔的用户 ID，被排除的用户不进行也不计入汇总。
func GetGrossMarginReport(c *gin.Context) {
	month := c.Query("month")
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	userIds := parseIdList(c.Query("user_ids"))
	if len(userIds) == 0 {
		if userId, _ := strconv.Atoi(c.Query("user_id")); userId > 0 {
			userIds = []int{userId}
		}
	}
	dimension := c.DefaultQuery("dimension", service.GrossMarginDimensionChannelUser)
	excludeUserIds := parseIdList(c.Query("exclude_user_ids"))
	report, err := service.GetMonthlyMarginReport(month, dimension, channelId, userIds, excludeUserIds)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}

// parseIdList 解析 "1,2,3" 这种逗号分隔的 ID 串，非法项直接忽略。
func parseIdList(raw string) []int {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	ids := make([]int, 0, len(parts))
	for _, part := range parts {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// GetChannelModelCostHistories 返回某个「渠道 × 模型」的进价变更历史。
func GetChannelModelCostHistories(c *gin.Context) {
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	modelName := strings.TrimSpace(c.Query("model_name"))
	if channelId <= 0 || modelName == "" {
		common.ApiError(c, errors.New("channel_id 与 model_name 必填"))
		return
	}
	items, err := model.ListChannelModelCostHistories(channelId, modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if items == nil {
		items = []model.ChannelModelCostHistory{}
	}
	common.ApiSuccess(c, items)
}

// DeleteChannelModelCostHistory 删除一条进价历史快照。
func DeleteChannelModelCostHistory(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Query("id"), 10, 64)
	if err := model.DeleteChannelModelCostHistory(id); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// UpdateChannelModelCostHistory 修正一条进价历史快照（仅审计记录，不改当前进价）。
func UpdateChannelModelCostHistory(c *gin.Context) {
	var req struct {
		Id            int64   `json:"id"`
		CostMode      string  `json:"cost_mode"`
		CostRatio     float64 `json:"cost_ratio"`
		InputPrice    float64 `json:"input_price"`
		OutputPrice   float64 `json:"output_price"`
		Remark        string  `json:"remark"`
		EffectiveTime int64   `json:"effective_time"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	id := req.Id
	if id <= 0 {
		id, _ = strconv.ParseInt(c.Query("id"), 10, 64)
	}
	item, err := model.UpdateChannelModelCostHistory(id, &model.ChannelModelCostHistory{
		CostMode:      strings.TrimSpace(req.CostMode),
		CostRatio:     req.CostRatio,
		InputPrice:    req.InputPrice,
		OutputPrice:   req.OutputPrice,
		Remark:        req.Remark,
		EffectiveTime: req.EffectiveTime,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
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
