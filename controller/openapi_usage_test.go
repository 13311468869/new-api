package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openAPIUsageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserAccessToken{}, &model.Token{}, &model.Log{}))
	previousRedis := common.RedisEnabled
	previousDB, previousLogDB, previousOpenAPIUsageDB := model.DB, model.LOG_DB, model.OpenAPIUsageDB
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = previousRedis
		model.DB, model.LOG_DB, model.OpenAPIUsageDB = previousDB, previousLogDB, previousOpenAPIUsageDB
	})
	model.DB = db
	model.LOG_DB = db
	model.OpenAPIUsageDB = db
	return db
}

func openAPIUsageTestUser(t *testing.T, db *gorm.DB, name string) *model.User {
	t.Helper()
	user := &model.User{
		Username: name,
		Password: "test-password",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		AffCode:  name,
	}
	require.NoError(t, db.Create(user).Error)
	return user
}

func openAPIUsageTestToken(t *testing.T, db *gorm.DB, userID int, scopes []string) (string, *model.UserAccessToken) {
	t.Helper()
	raw := model.AccessTokenPrefix + "test-" + time.Now().Format("150405.000000000") + "-" + userIDString(userID)
	token := &model.UserAccessToken{
		UserId:    userID,
		Name:      "openapi-test",
		TokenHash: model.AccessTokenFingerprint(raw),
		TokenHint: model.AccessTokenHint(raw),
		CreatedAt: common.GetTimestamp(),
	}
	require.NoError(t, token.SetScopes(scopes))
	require.NoError(t, db.Create(token).Error)
	return raw, token
}

func userIDString(id int) string {
	return string(rune('a' + id%26))
}

func openAPIUsageTestLog(t *testing.T, db *gorm.DB, userID, tokenID, logType int, requestID string, startedAt int64, other map[string]any) *model.Log {
	t.Helper()
	otherJSON, err := json.Marshal(other)
	require.NoError(t, err)
	log := &model.Log{
		UserId:           userID,
		Username:         "test",
		CreatedAt:        startedAt / 1000,
		Type:             logType,
		Content:          "test",
		ModelName:        "test-model",
		Quota:            500000,
		PromptTokens:     10,
		CompletionTokens: 20,
		TokenId:          tokenID,
		UseTime:          2,
		IsStream:         true,
		RequestId:        requestID,
		Other:            string(otherJSON),
	}
	require.NoError(t, db.Create(log).Error)
	return log
}

func openAPIUsageTestRequest(t *testing.T, rawKey, query string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/openapi/v1/logs?"+strings.ReplaceAll(query, " ", "%20"), nil)
	c.Request.Header.Set("Authorization", "Bearer "+rawKey)
	GetOpenAPIUsageLogs(c)
	return w
}

func TestOpenAPIUsageLogsBasic(t *testing.T) {
	db := openAPIUsageTestDB(t)
	user := openAPIUsageTestUser(t, db, "tenant-a")
	raw, _ := openAPIUsageTestToken(t, db, user.Id, []string{"usage:read"})
	now := time.Now()
	start := now.Add(-time.Hour)
	openAPIUsageTestLog(t, db, user.Id, 7, model.LogTypeError, "req_same", now.Add(-30*time.Minute).UnixMilli(), map[string]any{
		"client_ip": "1.1.1.1",
	})
	openAPIUsageTestLog(t, db, user.Id, 7, model.LogTypeConsume, "req_same", now.Add(-29*time.Minute).UnixMilli(), map[string]any{
		"client_ip":      "1.1.1.2",
		"user_discounts": map[string]any{"ratio": 0.8},
		"cache_tokens":   12,
		"stream_status":  map[string]any{"end_reason": "done"},
	})
	openAPIUsageTestLog(t, db, user.Id, 7, model.LogTypeConsume, "req_other", now.Add(-20*time.Minute).UnixMilli(), map[string]any{
		"client_ip": "1.1.1.3",
	})

	query := "start_time=" + start.Format("2006-01-02 15:04:05") + "&end_time=" + now.Format("2006-01-02 15:04:05")
	w := openAPIUsageTestRequest(t, raw, query)
	require.Equal(t, http.StatusOK, w.Code)

	var payload struct {
		Code    int                 `json:"code"`
		Message string              `json:"message"`
		Data    openAPIUsageLogData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
	require.Equal(t, 0, payload.Code)
	require.Equal(t, 2, payload.Data.Total)
	require.Len(t, payload.Data.Items, 2)
	require.Equal(t, "req_same", payload.Data.Items[0].RequestID)
	require.Equal(t, "done", payload.Data.Items[0].EndReason)
	require.InDelta(t, 0.8, payload.Data.Items[0].Discount, 0.0001)
	require.Equal(t, int64(12), payload.Data.Items[0].CacheReadTokens)
	require.Equal(t, "key_", payload.Data.Items[0].APIKeyID[:4])
	require.Equal(t, 1.0, payload.Data.Items[0].Cost)
}

func TestOpenAPIUsageLogsRangeAndPageLimits(t *testing.T) {
	db := openAPIUsageTestDB(t)
	user := openAPIUsageTestUser(t, db, "tenant-b")
	raw, _ := openAPIUsageTestToken(t, db, user.Id, []string{"usage:read"})
	now := time.Now()
	start := now.Add(-48 * time.Hour)
	query := "start_time=" + start.Format("2006-01-02 15:04:05") + "&end_time=" + now.Format("2006-01-02 15:04:05")
	w := openAPIUsageTestRequest(t, raw, query)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.JSONEq(t, `{"code":40002,"message":"time range exceeded","data":null}`, w.Body.String())

	w = openAPIUsageTestRequest(t, raw, "start_time="+now.Add(-time.Hour).Format("2006-01-02 15:04:05")+"&end_time="+now.Format("2006-01-02 15:04:05")+"&page_size=1001")
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.JSONEq(t, `{"code":40001,"message":"invalid parameter","data":null}`, w.Body.String())
}

func TestOpenAPIUsageLogsAuthAndScope(t *testing.T) {
	db := openAPIUsageTestDB(t)
	user := openAPIUsageTestUser(t, db, "tenant-c")
	_, _ = openAPIUsageTestToken(t, db, user.Id, []string{"profile:read"})
	raw, _ := openAPIUsageTestToken(t, db, user.Id, []string{"profile:read"})
	now := time.Now()
	query := "start_time=" + now.Add(-time.Hour).Format("2006-01-02 15:04:05") + "&end_time=" + now.Format("2006-01-02 15:04:05")
	w := openAPIUsageTestRequest(t, raw, query)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.JSONEq(t, `{"code":40301,"message":"forbidden","data":null}`, w.Body.String())

	w = openAPIUsageTestRequest(t, "sk-inference-key", query)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.JSONEq(t, `{"code":40101,"message":"unauthorized","data":null}`, w.Body.String())
}

func TestOpenAPIUsageLogsCrossTenantRequest(t *testing.T) {
	db := openAPIUsageTestDB(t)
	user := openAPIUsageTestUser(t, db, "tenant-d")
	other := openAPIUsageTestUser(t, db, "tenant-e")
	raw, _ := openAPIUsageTestToken(t, db, user.Id, []string{"usage:read"})
	now := time.Now()
	openAPIUsageTestLog(t, db, other.Id, 8, model.LogTypeConsume, "req_other_tenant", now.Add(-10*time.Minute).UnixMilli(), map[string]any{})
	query := "start_time=" + now.Add(-time.Hour).Format("2006-01-02 15:04:05") + "&end_time=" + now.Format("2006-01-02 15:04:05") + "&request_id=req_other_tenant"
	w := openAPIUsageTestRequest(t, raw, query)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.JSONEq(t, `{"code":40301,"message":"forbidden","data":null}`, w.Body.String())
}
