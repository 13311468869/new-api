package service

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/userpricing"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// UserChannelPin 是一次「客户指定渠道」的解析结果。
//
// 只要客户在该模型（精确名优先，其次 "*" 通配）上配置了 channel_id，就算
// 存在指定渠道：Channel 非空表示可用，Channel 为空表示不可用，Reason/Detail
// 说明原因。指定渠道是强制约束——调用方必须使用该渠道，或直接向客户报错，
// 不允许回退到默认的按优先级/分组选渠道。
type UserChannelPin struct {
	ChannelId int
	Channel   *model.Channel
	Group     string
	Reason    string
	Detail    string
	// Fallback 表示该行配置允许「指定渠道不可用时降级到其它渠道」。
	// Fallback 为 false 时调用方必须报错，不得换渠道。
	Fallback bool
}

// UserPinnedChannelError 表示客户指定渠道不可用。调用方收到它时应直接报错，
// 不得换渠道重试。
type UserPinnedChannelError struct {
	Model string
	Pin   *UserChannelPin
}

func (e *UserPinnedChannelError) Error() string {
	return UserPinnedChannelUnavailableMessage(e.Model, e.Pin)
}

// UserPinnedChannelUnavailableMessage 生成给客户看的中文说明。
func UserPinnedChannelUnavailableMessage(modelName string, pin *UserChannelPin) string {
	if pin == nil {
		return "该模型已指定渠道，但渠道当前不可用"
	}
	detail := pin.Detail
	if detail == "" {
		detail = "渠道当前不可用"
	}
	return fmt.Sprintf(
		"模型 %s 已固定使用渠道 #%d，但该渠道当前不可用（%s）。按折扣配置该模型只会走这个渠道，不会自动切换到其它渠道；请联系管理员恢复该渠道或调整折扣配置。",
		modelName, pin.ChannelId, detail,
	)
}

// UserPinUserId 返回当前请求的用户 ID（auth 中间件写在上下文里的那个）。
func UserPinUserId(c *gin.Context) int {
	if c == nil {
		return 0
	}
	userId := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	if userId <= 0 {
		userId = c.GetInt("id")
	}
	return userId
}

// ResolveUserChannelPinForRequest 用请求上下文里的用户、分组与渠道约束解析
// 客户指定渠道。第二个返回值表示「是否配置了指定渠道」。
func ResolveUserChannelPinForRequest(c *gin.Context, modelName string) (*UserChannelPin, bool) {
	if c == nil {
		return nil, false
	}
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	return ResolveUserChannelPin(c, UserPinUserId(c), group, modelName, GetChannelConstraints(c))
}

// ResolveUserChannelPin 解析客户在某个模型上「指定渠道」的配置。
//
// 返回 (pin, true) 表示确有指定；此时 pin.Channel 为空即为不可用，调用方应
// 以 pin.Detail 报错，不得回退默认选渠道。返回 (nil, false) 表示没有配置，
// 调用方继续走默认逻辑。
func ResolveUserChannelPin(
	c *gin.Context,
	userId int,
	group string,
	modelName string,
	constraints *dto.ChannelConstraints,
) (*UserChannelPin, bool) {
	if userId <= 0 || modelName == "" {
		return nil, false
	}

	discounts := userpricing.GetDiscounts(userId, modelName)
	if discounts.ChannelId <= 0 {
		return nil, false
	}

	pin := &UserChannelPin{ChannelId: discounts.ChannelId, Fallback: discounts.ChannelFallback}

	if group == "" {
		pin.Reason = "group_missing"
		pin.Detail = "请求没有可用的分组"
		logPinUnavailable(c, userId, modelName, pin)
		return pin, true
	}

	// 先取渠道本体再判线路：渠道被停用时优先报「渠道已停用」，
	// 否则停用渠道的能力行可能已失效，客户只会看到含糊的「没有可用线路」。
	// 走内存缓存取渠道，避免每个请求多一次数据库查询；缓存里是完整渠道（含 key）。
	channel, err := model.CacheGetChannel(discounts.ChannelId)
	if err != nil || channel == nil {
		pin.Reason = "channel_missing"
		pin.Detail = "渠道不存在或尚未加载"
		logPinUnavailable(c, userId, modelName, pin)
		return pin, true
	}
	if channel.Status != common.ChannelStatusEnabled {
		pin.Reason = "channel_disabled"
		pin.Detail = "渠道已停用"
		logPinUnavailable(c, userId, modelName, pin)
		return pin, true
	}

	matchedGroup, ok := pinGroupForChannel(c, group, modelName, discounts.ChannelId)
	if !ok {
		pin.Reason = "ability_miss"
		pin.Detail = fmt.Sprintf("该渠道在分组 %s 下没有模型 %s 的可用线路", group, modelName)
		logPinUnavailable(c, userId, modelName, pin)
		return pin, true
	}
	pin.Group = matchedGroup

	if constraints != nil {
		if ok, kind := model.ChannelSatisfiesFilters(channel, modelName, constraints.Filters); !ok {
			pin.Reason = "filter_" + string(kind)
			pin.Detail = "该渠道不满足本次请求的渠道约束（" + string(kind) + "）"
			logPinUnavailable(c, userId, modelName, pin)
			return pin, true
		}
	}

	pin.Channel = channel
	return pin, true
}

// UserPinnedChannelSelectError 把不可用的指定渠道转成统一的选渠道错误，
// HTTP 分发器与 Responses WebSocket 都会把它原样返回给客户。
func UserPinnedChannelSelectError(modelName string, pin *UserChannelPin) *ChannelSelectError {
	return &ChannelSelectError{
		StatusCode: http.StatusServiceUnavailable,
		Code:       types.ErrorCodeGetChannelFailed,
		Message:    UserPinnedChannelUnavailableMessage(modelName, pin),
	}
}

// ApplyUserPinnedAutoGroup 在 auto 分组下把实际命中分组写回上下文，
// 保证按分组倍率计费时用的是真正服务该渠道的分组。
func ApplyUserPinnedAutoGroup(c *gin.Context, group string, pin *UserChannelPin) {
	if c == nil || pin == nil || pin.Group == "" || group != "auto" {
		return
	}
	common.SetContextKey(c, constant.ContextKeyAutoGroup, pin.Group)
}

// pinGroupForChannel 判断指定渠道是否在当前分组（含 auto 分组展开）下服务
// 该模型，并返回实际命中的分组。
func pinGroupForChannel(c *gin.Context, group string, modelName string, channelId int) (string, bool) {
	if group != "auto" {
		return group, model.IsChannelEnabledForGroupModel(group, modelName, channelId)
	}
	if c == nil {
		return "", false
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	for _, g := range GetRequestAutoGroups(c, userGroup) {
		if model.IsChannelEnabledForGroupModel(g, modelName, channelId) {
			return g, true
		}
	}
	return "", false
}

func logPinUnavailable(c *gin.Context, userId int, modelName string, pin *UserChannelPin) {
	logger.LogWarn(c, common.LogText(
		"user pinned channel unavailable: user=%d model=%s channel=%d reason=%s fallback=%t detail=%s",
		userId, modelName, pin.ChannelId, pin.Reason, pin.Fallback, pin.Detail,
	))
}
