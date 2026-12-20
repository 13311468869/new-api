package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/userpricing"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	pinTestGroup = "pin-test"
	pinTestModel = "pin-model"
	pinVipGroup  = "vip"
)

func TestDistributePrefersUserPinnedChannel(t *testing.T) {
	require.NoError(t, i18n.Init())
	autoGroups := setting.AutoGroups2JsonString()
	usableGroups := setting.UserUsableGroups2JSONString()
	groupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(autoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(groupRatios))
	})
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["`+pinTestGroup+`","`+pinVipGroup+`"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"`+pinTestGroup+`":"Pin","`+pinVipGroup+`":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"`+pinTestGroup+`":1,"`+pinVipGroup+`":1}`))

	db := setupChannelRoutingTestDB(t, "sqlite")
	require.NoError(t, db.AutoMigrate(&model.UserModelDiscount{}))
	common.MemoryCacheEnabled = true

	channelA := createPinTestChannel(t, db, pinTestGroup, pinTestModel, 1)
	channelB := createPinTestChannel(t, db, pinTestGroup, pinTestModel, 10)
	channelVip := createPinTestChannel(t, db, pinVipGroup, pinTestModel, 5)
	model.InitChannelCache()

	const pinUser, plainUser, wildcardUser = 101, 102, 103

	code, baseline, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, plainUser, pinTestModel)
	require.Equal(t, http.StatusNoContent, code, "无折扣配置时应按原有逻辑正常选渠道")
	require.NotZero(t, baseline)
	pinned := channelA.Id
	if baseline == channelA.Id {
		pinned = channelB.Id
	}

	t.Run("没有指定渠道时保持默认选择", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: 0},
		)
		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		assert.Equal(t, baseline, got, "channel_id 为 0 时不应改变默认选渠道结果")
	})

	t.Run("指定渠道优先于默认选择", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: pinned},
			model.UserModelDiscount{UserId: wildcardUser, ModelName: model.DiscountItemWildcard, DiscountRatio: 1, ChannelId: pinned},
		)
		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		assert.Equal(t, pinned, got, "该客户该模型应走指定渠道")

		code, got, _ = runDistributeRequest(t, pinTestGroup, pinTestGroup, plainUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		assert.Equal(t, baseline, got, "未配置折扣的客户不应被影响")
	})

	t.Run("通配行指定渠道同样生效", func(t *testing.T) {
		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, wildcardUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		assert.Equal(t, pinned, got, "* 行上的指定渠道应对该模型生效")
	})

	t.Run("auto 分组下指定渠道生效", func(t *testing.T) {
		code, got, _ := runDistributeRequest(t, "auto", pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		assert.Equal(t, pinned, got, "auto 分组展开后应识别指定渠道")
	})

	t.Run("指定渠道停用时直接报错", func(t *testing.T) {
		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code)
		require.Equal(t, pinned, got)

		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
			Update("status", common.ChannelStatusManuallyDisabled).Error)
		model.InitChannelCache()
		t.Cleanup(func() {
			require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
				Update("status", common.ChannelStatusEnabled).Error)
			model.InitChannelCache()
		})

		code, got, body := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusServiceUnavailable, code, "指定渠道停用时必须直接报错")
		require.Zero(t, got, "指定渠道停用时不能回退到其它渠道")
		assert.Contains(t, body, "已固定使用渠道", "错误信息应说明该模型固定使用哪个渠道")
		assert.Contains(t, body, "不会自动切换到其它渠道", "错误信息应说明不会换渠道")
	})

	t.Run("指定渠道不服务该模型时直接报错", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: channelVip.Id},
		)
		code, got, body := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusServiceUnavailable, code, "渠道不在客户分组内时必须报错")
		require.Zero(t, got, "不能回退到其它分组/渠道")
		assert.Contains(t, body, "已固定使用渠道")
	})

	t.Run("指定渠道不存在时直接报错", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: 999999},
		)
		code, got, body := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusServiceUnavailable, code, "渠道不存在时必须报错")
		require.Zero(t, got, "不能回退到其它渠道")
		assert.Contains(t, body, "已固定使用渠道")
	})

	t.Run("允许降级时渠道停用回退默认", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: pinned, ChannelFallback: true},
		)
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
			Update("status", common.ChannelStatusManuallyDisabled).Error)
		model.InitChannelCache()
		t.Cleanup(func() {
			require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
				Update("status", common.ChannelStatusEnabled).Error)
			model.InitChannelCache()
		})

		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code, "配置允许降级时不应报错")
		assert.Equal(t, baseline, got, "允许降级时应回退默认选渠道")
	})

	t.Run("允许降级时渠道不在分组内回退默认", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: channelVip.Id, ChannelFallback: true},
		)
		code, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
		require.Equal(t, http.StatusNoContent, code, "配置允许降级时不应报错")
		assert.Equal(t, baseline, got, "渠道不可用时允许降级应回退默认")
	})

	t.Run("允许降级时重试可用其它渠道", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: pinned, ChannelFallback: true},
		)
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
			Update("status", common.ChannelStatusManuallyDisabled).Error)
		model.InitChannelCache()
		t.Cleanup(func() {
			require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
				Update("status", common.ChannelStatusEnabled).Error)
			model.InitChannelCache()
		})

		param := &service.RetryParam{
			Ctx:         newPinTestContext(pinUser),
			TokenGroup:  pinTestGroup,
			ModelName:   pinTestModel,
			RequestPath: "/v1/chat/completions",
			Retry:       common.GetPointer(3),
		}
		got, _, err := service.CacheGetRandomSatisfiedChannel(param)
		require.NoError(t, err)
		require.NotNil(t, got, "允许降级时应选到其它可用渠道")
		assert.NotEqual(t, pinned, got.Id, "降级后不应命中已停用的指定渠道")
	})

	t.Run("并发请求均命中指定渠道", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: pinned},
		)
		var wg sync.WaitGroup
		results := make([]int, 20)
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				_, got, _ := runDistributeRequest(t, pinTestGroup, pinTestGroup, pinUser, pinTestModel)
				results[index] = got
			}(i)
		}
		wg.Wait()
		for _, got := range results {
			assert.Equal(t, pinned, got, "并发下也应稳定走指定渠道")
		}
	})

	t.Run("重试时仍只用指定渠道", func(t *testing.T) {
		setUserModelDiscounts(t, db,
			model.UserModelDiscount{UserId: pinUser, ModelName: pinTestModel, DiscountRatio: 1, ChannelId: pinned},
		)
		param := &service.RetryParam{
			Ctx:         newPinTestContext(pinUser),
			TokenGroup:  pinTestGroup,
			ModelName:   pinTestModel,
			RequestPath: "/v1/chat/completions",
			Retry:       common.GetPointer(3),
		}
		got, group, err := service.CacheGetRandomSatisfiedChannel(param)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, pinned, got.Id, "重试时应重新命中同一个指定渠道")
		assert.Equal(t, pinTestGroup, group)

		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
			Update("status", common.ChannelStatusManuallyDisabled).Error)
		model.InitChannelCache()
		t.Cleanup(func() {
			require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", pinned).
				Update("status", common.ChannelStatusEnabled).Error)
			model.InitChannelCache()
		})

		got, _, err = service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
			Ctx:         newPinTestContext(pinUser),
			TokenGroup:  pinTestGroup,
			ModelName:   pinTestModel,
			RequestPath: "/v1/chat/completions",
			Retry:       common.GetPointer(3),
		})
		require.Error(t, err, "重试时指定渠道不可用必须报错")
		assert.Nil(t, got, "不能换成其它渠道")
		var pinErr *service.UserPinnedChannelError
		require.ErrorAs(t, err, &pinErr)
	})

	// 清理，避免影响同包其它用例读到的客户倍率缓存。
	setUserModelDiscounts(t, db)
}

func newPinTestContext(userId int) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, pinTestGroup)
	common.SetContextKey(c, constant.ContextKeyUserGroup, pinTestGroup)
	common.SetContextKey(c, constant.ContextKeyUserId, userId)
	return c
}

func createPinTestChannel(t *testing.T, db *gorm.DB, group string, modelName string, priority int64) *model.Channel {
	t.Helper()
	channel := &model.Channel{
		Type:     constant.ChannelTypeOpenAI,
		Group:    group,
		Models:   modelName,
		Status:   common.ChannelStatusEnabled,
		Priority: common.GetPointer(priority),
		Key:      "pin-test-key",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(db))
	return channel
}

func setUserModelDiscounts(t *testing.T, db *gorm.DB, rows ...model.UserModelDiscount) {
	t.Helper()
	require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.UserModelDiscount{}).Error)
	for i := range rows {
		rows[i].Enabled = true
		if rows[i].DiscountRatio == 0 {
			rows[i].DiscountRatio = 1
		}
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	require.NoError(t, userpricing.Reload())
}

func runDistributeRequest(t *testing.T, group string, userGroup string, userId int, modelName string) (int, int, string) {
	t.Helper()
	var selected int
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
		common.SetContextKey(c, constant.ContextKeyUserId, userId)
	}, Distribute(), func(c *gin.Context) {
		selected = common.GetContextKeyInt(c, constant.ContextKeyChannelId)
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":%q}`, modelName)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "en")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w.Code, selected, w.Body.String()
}
