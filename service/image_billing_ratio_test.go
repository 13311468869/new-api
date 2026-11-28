package service

import (
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureBilling 记录预扣额度，避免单测触碰真实钱包。
type captureBilling struct{ quota int }

func (b *captureBilling) Settle(int) error                { return nil }
func (b *captureBilling) Refund(*gin.Context)             {}
func (b *captureBilling) NeedsRefund() bool               { return false }
func (b *captureBilling) GetPreConsumedQuota() int        { return b.quota }
func (b *captureBilling) Reserve(t int) error             { b.quota = t; return nil }
func (b *captureBilling) ReserveBeforeSubmit(t int) error { b.quota = t; return nil }

func newImageRelayInfo(imageQuotaBeforeGroup float64, modelPrice float64, usePrice bool, set bool, ratio float64) (*relaycommon.RelayInfo, *captureBilling) {
	billing := &captureBilling{}
	return &relaycommon.RelayInfo{
		Billing:               billing,
		ImageQuotaBeforeGroup: imageQuotaBeforeGroup,
		PriceData: hosttypes.PriceData{
			UsePrice:         usePrice,
			ModelPrice:       modelPrice,
			GroupRatioInfo:   hosttypes.GroupRatioInfo{GroupRatio: 1},
			CustomerRatio:    ratio,
			CustomerRatioSet: set,
		},
	}, billing
}

// 按次计费的图片（UsePrice）：客户倍率必须作用在最终额度上。
func TestImageBillingCustomerRatioOnFixedPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	full, fullBilling := newImageRelayInfo(0, 0.02, true, false, 0)
	require.Nil(t, PrepareImageBillingForRequest(ctx, full, 2), "原价预扣不应报错")
	fullQuota := fullBilling.quota
	require.NotZero(t, fullQuota, "原价预扣必须大于 0")

	half, halfBilling := newImageRelayInfo(0, 0.02, true, true, 0.5)
	require.Nil(t, PrepareImageBillingForRequest(ctx, half, 2))
	assert.InDelta(t, float64(fullQuota)*0.5, float64(halfBilling.quota), 1, "倍率 0.5 应恰好半价")

	unit, unitBilling := newImageRelayInfo(0, 0.02, true, true, 1)
	require.Nil(t, PrepareImageBillingForRequest(ctx, unit, 2))
	assert.Equal(t, fullQuota, unitBilling.quota, "倍率 1 应等于原价")

	free, freeBilling := newImageRelayInfo(0, 0.02, true, true, 0)
	require.Nil(t, PrepareImageBillingForRequest(ctx, free, 2))
	assert.Equal(t, 0, freeBilling.quota, "倍率 0 必须免费")
}

// 未配置倍率（CustomerRatioSet=false）时即使残留非 1 的数值也必须按原价。
func TestImageBillingUnsetRatioKeepsFullPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	base, baseBilling := newImageRelayInfo(0, 0.02, true, false, 0)
	require.Nil(t, PrepareImageBillingForRequest(ctx, base, 1))

	residual, residualBilling := newImageRelayInfo(0, 0.02, true, false, 0.5)
	require.Nil(t, PrepareImageBillingForRequest(ctx, residual, 1))
	assert.Equal(t, baseBilling.quota, residualBilling.quota, "未配置倍率时不得打折")
}

// 非按次计费（按 token 折算的图片额度）：倍率同样作用在最终额度上。
func TestImageBillingCustomerRatioOnTokenBasedQuota(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	base, baseBilling := newImageRelayInfo(5000, 0, false, false, 0)
	require.Nil(t, PrepareImageBillingForRequest(ctx, base, 1))
	require.Equal(t, 5000, baseBilling.quota)

	half, halfBilling := newImageRelayInfo(5000, 0, false, true, 0.5)
	require.Nil(t, PrepareImageBillingForRequest(ctx, half, 1))
	assert.InDelta(t, 2500, halfBilling.quota, 1)

	free, freeBilling := newImageRelayInfo(5000, 0, false, true, 0)
	require.Nil(t, PrepareImageBillingForRequest(ctx, free, 1))
	assert.Equal(t, 0, freeBilling.quota)
}
