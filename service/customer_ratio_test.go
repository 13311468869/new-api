package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/pkg/userpricing"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 未配置客户倍率时必须保持原价，配置 0.5 才是半价，配置 0 必须免费。
func TestCalculateTextQuotaSummaryAppliesCustomerRatioToFinalPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	newRelayInfo := func(set bool, ratio float64) *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			OriginModelName: "test-model",
			PriceData: hosttypes.PriceData{
				ModelRatio:       1,
				CompletionRatio:  1,
				GroupRatioInfo:   hosttypes.GroupRatioInfo{GroupRatio: 1},
				CustomerRatio:    ratio,
				CustomerRatioSet: set,
			},
		}
	}
	usage := &dto.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500}

	unset := calculateTextQuotaSummary(ctx, newRelayInfo(false, 0), usage)
	full := calculateTextQuotaSummary(ctx, newRelayInfo(true, 1), usage)
	half := calculateTextQuotaSummary(ctx, newRelayInfo(true, 0.5), usage)
	free := calculateTextQuotaSummary(ctx, newRelayInfo(true, 0), usage)

	require.NotZero(t, full.Quota)
	assert.Equal(t, full.Quota, unset.Quota, "未配置倍率应与原价一致")
	assert.InDelta(t, float64(full.Quota)*0.5, float64(half.Quota), 2)
	assert.Equal(t, 0, free.Quota, "倍率 0 必须免费")
}

// 客户倍率作用于最终价格：0.5 应恰好是原价的一半，1 为原价，0 为免费。
func TestCalculateAudioQuotaAppliesCustomerRatioToFinalPrice(t *testing.T) {
	base := QuotaInfo{
		InputDetails:  TokenDetails{TextTokens: 1000, AudioTokens: 200},
		OutputDetails: TokenDetails{TextTokens: 500, AudioTokens: 100},
		ModelName:     "test-model",
		ModelRatio:    1,
		GroupRatio:    1,
		Discounts:     userpricing.NeutralDiscounts(),
	}

	full, _ := calculateAudioQuota(base)

	half := base
	half.Discounts = userpricing.Discounts{Ratio: 0.5}
	halfQuota, _ := calculateAudioQuota(half)

	free := base
	free.Discounts = userpricing.Discounts{Ratio: 0}
	freeQuota, _ := calculateAudioQuota(free)

	require.NotZero(t, full)
	assert.InDelta(t, float64(full)*0.5, float64(halfQuota), 1)
	assert.Equal(t, 0, freeQuota, "倍率 0 必须免费")
}

// 按次计费（UsePrice）同样走客户倍率。
func TestCalculateAudioQuotaAppliesCustomerRatioToFixedPrice(t *testing.T) {
	base := QuotaInfo{
		UsePrice:   true,
		ModelPrice: 0.02,
		GroupRatio: 1,
		Discounts:  userpricing.NeutralDiscounts(),
	}

	full, _ := calculateAudioQuota(base)

	half := base
	half.Discounts = userpricing.Discounts{Ratio: 0.5}
	halfQuota, _ := calculateAudioQuota(half)

	require.NotZero(t, full)
	assert.InDelta(t, float64(full)*0.5, float64(halfQuota), 1)
}
