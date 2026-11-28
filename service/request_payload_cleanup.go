package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	relayRequestPayloadRetention  = 24 * time.Hour
	requestPayloadCleanupInterval = time.Hour
)

// StartRequestPayloadCleanup 定期清理客户请求报文，只保留最近 24 小时。
// 只有主节点执行，避免多实例重复清扫。
func StartRequestPayloadCleanup() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		cleanupRequestPayloads()
		ticker := time.NewTicker(requestPayloadCleanupInterval)
		defer ticker.Stop()
		for range ticker.C {
			cleanupRequestPayloads()
		}
	}()
}

func cleanupRequestPayloads() {
	cutoff := time.Now().Add(-relayRequestPayloadRetention).Unix()
	deleted, err := model.DeleteExpiredRelayRequestPayloads(cutoff, 1000)
	if err != nil {
		common.SysError(common.LogText("failed to clean up request payloads: %s", err.Error()))
		return
	}
	if deleted > 0 {
		common.SysLog(common.LogText("cleaned up %d request payloads older than %s", deleted, relayRequestPayloadRetention.String()))
	}
}
