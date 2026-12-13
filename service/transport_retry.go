package service

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	// ReasonTransportRetry marks the decision that spends the extra attempt
	// granted to a request whose connection died before the upstream answered.
	ReasonTransportRetry = "transport_retry"

	transportRetryContextKey    = "transport_retry_state"
	transportRetryMaxPerRequest = 1
)

type transportRetryState struct {
	used int
}

func transportRetryStateOf(c *gin.Context) *transportRetryState {
	if c == nil {
		return &transportRetryState{}
	}
	if value, ok := c.Get(transportRetryContextKey); ok {
		if state, ok := value.(*transportRetryState); ok {
			return state
		}
	}
	state := &transportRetryState{}
	c.Set(transportRetryContextKey, state)
	return state
}

// transportRetryBreaker is a process-local storm guard: once too many transport
// failures land inside the configured window, the extra attempt is withheld for
// the cooldown so a wide outage cannot double the request volume.
var transportRetryBreaker = struct {
	mu       sync.Mutex
	windowAt time.Time
	fails    int
	openTill time.Time
}{windowAt: time.Now()}

func breakerWindow() time.Duration {
	if common.RelayTransportRetryBreakerWindow <= 0 {
		return 10 * time.Second
	}
	return time.Duration(common.RelayTransportRetryBreakerWindow) * time.Second
}

func breakerCooldown() time.Duration {
	if common.RelayTransportRetryBreakerCooldown <= 0 {
		return 30 * time.Second
	}
	return time.Duration(common.RelayTransportRetryBreakerCooldown) * time.Second
}

func breakerFailLimit() int {
	if common.RelayTransportRetryBreakerFails <= 0 {
		return 10
	}
	return common.RelayTransportRetryBreakerFails
}

// breakerAllows reports whether the extra attempt may be spent now.
func breakerAllows(now time.Time) bool {
	transportRetryBreaker.mu.Lock()
	defer transportRetryBreaker.mu.Unlock()
	if now.Before(transportRetryBreaker.openTill) {
		return false
	}
	if now.Sub(transportRetryBreaker.windowAt) > breakerWindow() {
		transportRetryBreaker.windowAt = now
		transportRetryBreaker.fails = 0
	}
	return true
}

// breakerNoteFailure counts one transport failure and opens the breaker when the
// window fills. It returns true when this failure opened the breaker.
func breakerNoteFailure(now time.Time) bool {
	transportRetryBreaker.mu.Lock()
	defer transportRetryBreaker.mu.Unlock()
	if now.Sub(transportRetryBreaker.windowAt) > breakerWindow() {
		transportRetryBreaker.windowAt = now
		transportRetryBreaker.fails = 0
	}
	transportRetryBreaker.fails++
	if transportRetryBreaker.fails < breakerFailLimit() {
		return false
	}
	transportRetryBreaker.openTill = now.Add(breakerCooldown())
	transportRetryBreaker.windowAt = now
	transportRetryBreaker.fails = 0
	return true
}

// ResetTransportRetryBreaker clears the breaker state. Tests use it; the runtime
// never needs to.
func ResetTransportRetryBreaker() {
	transportRetryBreaker.mu.Lock()
	defer transportRetryBreaker.mu.Unlock()
	transportRetryBreaker.windowAt = time.Now()
	transportRetryBreaker.fails = 0
	transportRetryBreaker.openTill = time.Time{}
}

// IsTransportFailure reports whether the attempt died in the transport layer
// before the upstream produced any answer: connection reset, TLS handshake
// failure, dial error and the like. These requests are safe to replay because
// no upstream response was started.
func IsTransportFailure(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	return err.GetErrorCode() == types.ErrorCodeDoRequestFailed || RelayErrorSource(err) == "transport"
}

// TransportRetryDecision returns the decision for the single extra attempt
// granted after the normal retry budget is exhausted. ok is false when no extra
// attempt applies, and DecideRelayRetry then keeps the budget-exhausted reason.
func TransportRetryDecision(c *gin.Context, err *types.NewAPIError) (PolicyDecision, bool) {
	if c == nil || !common.RelayTransportRetryEnabled || !IsTransportFailure(err) {
		return PolicyDecision{}, false
	}
	state := transportRetryStateOf(c)
	if state.used >= transportRetryMaxPerRequest {
		return PolicyDecision{}, false
	}
	now := time.Now()
	if !breakerAllows(now) {
		return PolicyDecision{Action: "stop", Reason: "transport_retry_breaker_open", Source: "system"}, true
	}
	state.used++
	breakerNoteFailure(now)
	return PolicyDecision{Action: "retry", Reason: ReasonTransportRetry, Source: "system"}, true
}

// IsTransportRetryDecision reports whether the decision spends the extra
// transport attempt, so the caller knows it may run one attempt past the budget.
func IsTransportRetryDecision(decision PolicyDecision) bool {
	return decision.Action == "retry" && decision.Reason == ReasonTransportRetry
}
