package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

const (
	logOtherClientIPKey     = "client_ip"
	logOtherStartedAtMsKey  = "started_at_ms"
	logOtherFinishedAtMsKey = "finished_at_ms"
)

// decorateUsageLogOther adds the fields required by the external usage API
// without changing the logs table. The values live in the existing user-visible
// "other" JSON, so old rows stay valid and no migration is needed.
func decorateUsageLogOther(c *gin.Context, other *LogOther, createdAt int64, useTimeSeconds int) {
	if other == nil {
		return
	}

	finishedAtMs := time.Now().UnixMilli()
	startedAtMs := createdAt * 1000
	if useTimeSeconds > 0 {
		startedAtMs -= int64(useTimeSeconds) * 1000
	}
	if c != nil {
		if start, ok := common.GetContextKeyType[time.Time](c, constant.ContextKeyRequestStartTime); ok && !start.IsZero() {
			startedAtMs = start.UnixMilli()
		}
		if c.Request != nil {
			if ip := c.ClientIP(); ip != "" {
				other.SetPublic(logOtherClientIPKey, ip)
			}
		}
	}
	if startedAtMs > 0 {
		other.SetPublic(logOtherStartedAtMsKey, startedAtMs)
	}
	other.SetPublic(logOtherFinishedAtMsKey, finishedAtMs)
}
