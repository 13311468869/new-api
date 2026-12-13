package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func transportErr() *types.NewAPIError {
	// Shape of a connection that dies before the upstream answers: no status
	// code, transport error code.
	return types.NewError(errors.New("read tcp 10.0.0.1:443: read: connection reset by peer"), types.ErrorCodeDoRequestFailed)
}

func statusErr(status int) *types.NewAPIError {
	return types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, status)
}

func newTransportRetryContext() *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func withTransportRetrySettings(t *testing.T, enabled bool, fails, window, cooldown int) {
	t.Helper()
	prevEnabled := common.RelayTransportRetryEnabled
	prevFails := common.RelayTransportRetryBreakerFails
	prevWindow := common.RelayTransportRetryBreakerWindow
	prevCooldown := common.RelayTransportRetryBreakerCooldown
	common.RelayTransportRetryEnabled = enabled
	common.RelayTransportRetryBreakerFails = fails
	common.RelayTransportRetryBreakerWindow = window
	common.RelayTransportRetryBreakerCooldown = cooldown
	ResetTransportRetryBreaker()
	t.Cleanup(func() {
		common.RelayTransportRetryEnabled = prevEnabled
		common.RelayTransportRetryBreakerFails = prevFails
		common.RelayTransportRetryBreakerWindow = prevWindow
		common.RelayTransportRetryBreakerCooldown = prevCooldown
		ResetTransportRetryBreaker()
	})
}

func TestTransportRetryGivesOneExtraAttemptAtExhaustedBudget(t *testing.T) {
	withTransportRetrySettings(t, true, 10, 10, 30)
	c := newTransportRetryContext()

	decision := DecideRelayRetry(c, transportErr(), 0)
	assert.Equal(t, PolicyDecision{Action: "retry", Reason: ReasonTransportRetry, Source: "system"}, decision)
	assert.True(t, IsTransportRetryDecision(decision))

	// The second transport failure of the same request must not replay again.
	decision = DecideRelayRetry(c, transportErr(), -1)
	assert.Equal(t, "stop", decision.Action)
	assert.Equal(t, "attempt_budget_exhausted", decision.Reason)
	assert.False(t, IsTransportRetryDecision(decision))
}

func TestTransportRetrySkipsNonTransportErrors(t *testing.T) {
	withTransportRetrySettings(t, true, 10, 10, 30)
	c := newTransportRetryContext()

	// Upstream answered with a status code: the request reached the upstream,
	// so replaying it is the administrator's retry_times decision, not ours.
	decision := DecideRelayRetry(c, statusErr(http.StatusInternalServerError), 0)
	assert.Equal(t, "stop", decision.Action)
	assert.Equal(t, "attempt_budget_exhausted", decision.Reason)

	// A local validation error never touches the network.
	localErr := types.NewErrorWithStatusCode(errors.New("bad request"), types.ErrorCodeInvalidRequest, http.StatusBadRequest)
	decision = DecideRelayRetry(c, localErr, 0)
	assert.Equal(t, "attempt_budget_exhausted", decision.Reason)
}

func TestTransportRetryRespectsDisabledSwitch(t *testing.T) {
	withTransportRetrySettings(t, false, 10, 10, 30)
	c := newTransportRetryContext()

	decision := DecideRelayRetry(c, transportErr(), 0)
	assert.Equal(t, "stop", decision.Action)
	assert.Equal(t, "attempt_budget_exhausted", decision.Reason)
}

func TestTransportRetryDoesNotEatConfiguredBudget(t *testing.T) {
	withTransportRetrySettings(t, true, 10, 10, 30)
	c := newTransportRetryContext()

	// retry_times >= 1 keeps its own semantics: the status rule decides first.
	decision := DecideRelayRetry(c, statusErr(http.StatusTooManyRequests), 1)
	assert.Equal(t, PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}, decision)
}

func TestTransportRetryBreakerOpensOnStorm(t *testing.T) {
	withTransportRetrySettings(t, true, 3, 10, 30)

	// Three requests spend their extra attempt inside the window.
	for i := 0; i < 3; i++ {
		decision := DecideRelayRetry(newTransportRetryContext(), transportErr(), 0)
		require.Equal(t, ReasonTransportRetry, decision.Reason)
	}

	// The storm filled the window: the next request is refused, plainly labelled.
	decision := DecideRelayRetry(newTransportRetryContext(), transportErr(), 0)
	assert.Equal(t, "stop", decision.Action)
	assert.Equal(t, "transport_retry_breaker_open", decision.Reason)
	assert.False(t, IsTransportRetryDecision(decision))

	// A different request is refused too while the breaker stays open.
	decision = DecideRelayRetry(newTransportRetryContext(), transportErr(), 0)
	assert.Equal(t, "transport_retry_breaker_open", decision.Reason)
}

func TestTransportRetryBreakerRecoversAfterCooldown(t *testing.T) {
	withTransportRetrySettings(t, true, 2, 10, 30)

	first := newTransportRetryContext()
	require.Equal(t, ReasonTransportRetry, DecideRelayRetry(first, transportErr(), 0).Reason)
	require.Equal(t, ReasonTransportRetry, DecideRelayRetry(newTransportRetryContext(), transportErr(), 0).Reason)

	// Simulate the cooldown having elapsed by shifting both the window and the
	// open marker into the past.
	shift := func(d time.Duration) {
		transportRetryBreaker.mu.Lock()
		defer transportRetryBreaker.mu.Unlock()
		transportRetryBreaker.windowAt = transportRetryBreaker.windowAt.Add(d)
		transportRetryBreaker.openTill = transportRetryBreaker.openTill.Add(d)
	}
	shift(-60 * time.Second)

	decision := DecideRelayRetry(newTransportRetryContext(), transportErr(), 0)
	assert.Equal(t, ReasonTransportRetry, decision.Reason)
}

func TestIsTransportFailureClassifiesErrors(t *testing.T) {
	assert.True(t, IsTransportFailure(transportErr()))
	assert.False(t, IsTransportFailure(statusErr(http.StatusInternalServerError)))
	assert.False(t, IsTransportFailure(nil))
}
