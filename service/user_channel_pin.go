package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/userpricing"

	"github.com/gin-gonic/gin"
)

// ResolveUserPinnedChannel 解析客户在某个模型上「指定渠道」的配置。
//
// 命中条件全部满足才返回渠道，任何一条不满足都返回 nil，由调用方回退到默认
// 按优先级/分组选渠道的逻辑，避免配置错误导致请求失败：
//  1. 该客户在该模型（精确名，其次 "*" 通配）上配置了 channel_id；
//  2. 渠道在用户分组下确实能服务这个模型（ability 命中）；
//  3. 渠道状态是启用；
//  4. 渠道满足本次请求的渠道约束（请求路径、任务插件身份等过滤器）。
func ResolveUserPinnedChannel(
	c *gin.Context,
	userId int,
	group string,
	modelName string,
	constraints *dto.ChannelConstraints,
) *model.Channel {
	if userId <= 0 || group == "" || modelName == "" {
		return nil
	}

	discounts := userpricing.GetDiscounts(userId, modelName)
	if discounts.ChannelId <= 0 {
		return nil
	}

	channelId := discounts.ChannelId
	if !pinGroupAllowsChannel(c, group, modelName, channelId) {
		logPinFallback(c, userId, modelName, channelId, "ability_miss")
		return nil
	}

	// 走内存缓存取渠道，避免每个请求多一次数据库查询；缓存里是完整渠道（含 key）。
	channel, err := model.CacheGetChannel(channelId)
	if err != nil || channel == nil {
		logPinFallback(c, userId, modelName, channelId, "channel_missing")
		return nil
	}
	if channel.Status != common.ChannelStatusEnabled {
		logPinFallback(c, userId, modelName, channelId, "channel_disabled")
		return nil
	}

	if constraints != nil {
		if ok, kind := model.ChannelSatisfiesFilters(channel, modelName, constraints.Filters); !ok {
			logPinFallback(c, userId, modelName, channelId, "filter_"+string(kind))
			return nil
		}
	}
	return channel
}

// pinGroupAllowsChannel 判断指定渠道是否在当前分组（含 auto 分组展开）下服务该模型。
func pinGroupAllowsChannel(c *gin.Context, group string, modelName string, channelId int) bool {
	if group != "auto" {
		return model.IsChannelEnabledForGroupModel(group, modelName, channelId)
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	return model.IsChannelEnabledForAnyGroupModel(GetRequestAutoGroups(c, userGroup), modelName, channelId)
}

// logPinFallback 只在调低级别记录一次，便于事后核对「为什么没走指定渠道」。
func logPinFallback(c *gin.Context, userId int, modelName string, channelId int, reason string) {
	logger.LogDebug(c, "user pinned channel skipped: user=%d model=%s channel=%d reason=%s", userId, modelName, channelId, reason)
}
