package model

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRecordConsumeLogAddsOpenAPIUsageMetadata(t *testing.T) {
	db := openAPIUsageModelTestDB(t)
	user := &User{Username: "metadata-user", Password: "test-password", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, AffCode: "metadata-aff"}
	require.NoError(t, db.Create(user).Error)

	previousLogConsume := common.LogConsumeEnabled
	previousDataExport := common.DataExportEnabled
	common.LogConsumeEnabled = true
	common.DataExportEnabled = false
	t.Cleanup(func() {
		common.LogConsumeEnabled = previousLogConsume
		common.DataExportEnabled = previousDataExport
	})

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Request.RemoteAddr = "203.0.113.10:1234"
	c.Set(common.RequestIdKey, "req_metadata")
	c.Set("username", user.Username)
	requestStart := time.Now().Add(-2 * time.Second)
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, requestStart)

	other := NewLogOther()
	other.SetPublic("cache_tokens", 9)
	RecordConsumeLog(c, user.Id, RecordConsumeLogParams{
		ModelName:        "test-model",
		TokenId:          7,
		UseTimeSeconds:   2,
		PromptTokens:     5,
		CompletionTokens: 6,
		Quota:            100,
		Other:            other,
	})

	var log Log
	require.NoError(t, db.Where("user_id = ? AND request_id = ?", user.Id, "req_metadata").First(&log).Error)
	require.NotEmpty(t, log.Other)
	var snapshot map[string]any
	require.NoError(t, common.Unmarshal([]byte(log.Other), &snapshot))
	require.NotEmpty(t, snapshot["client_ip"])
	require.NotZero(t, snapshot["started_at_ms"])
	require.NotZero(t, snapshot["finished_at_ms"])
	require.InDelta(t, float64(requestStart.UnixMilli()), snapshot["started_at_ms"], 1)
}
