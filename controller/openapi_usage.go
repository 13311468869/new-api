package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	openAPIUsageMaxRangeSeconds = 24 * 60 * 60
	openAPIUsageMaxPageSize     = 1000
	openAPIUsageQueryTimeout    = 5 * time.Second
	openAPIUsageLookbackSeconds = 24 * 60 * 60
	openAPIUsageGlobalLimit     = 2
	openAPIUsagePerKeyInterval  = time.Second
)

var openAPILocation = time.FixedZone("CST", 8*60*60)

type openAPIRateState struct {
	last   time.Time
	active bool
}

var (
	openAPIUsageGlobalSem = make(chan struct{}, openAPIUsageGlobalLimit)
	openAPIUsageRateMu    sync.Mutex
	openAPIUsageRate      = make(map[int]*openAPIRateState)
)

type openAPIUsageLogItem struct {
	RequestID           string  `json:"request_id"`
	APIKeyID            string  `json:"api_key_id"`
	ModelName           string  `json:"model_name"`
	IsStream            bool    `json:"is_stream"`
	Discount            float64 `json:"discount"`
	StartedAt           string  `json:"started_at"`
	FinishedAt          string  `json:"finished_at"`
	EndReason           string  `json:"end_reason"`
	ClientIP            string  `json:"client_ip"`
	PromptTokens        int64   `json:"prompt_tokens"`
	CompletionTokens    int64   `json:"completion_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheWrite5mTokens  int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens  int64   `json:"cache_write_1h_tokens"`
	CacheWrite30mTokens int64   `json:"cache_write_30m_tokens"`
	CacheWrite12hTokens int64   `json:"cache_write_12h_tokens"`
	CacheWriteTokens    int64   `json:"cache_write_tokens"`
	Currency            int     `json:"currency"`
	Cost                float64 `json:"cost"`
}

type openAPIUsageLogData struct {
	Page     int                   `json:"page"`
	PageSize int                   `json:"page_size"`
	Total    int                   `json:"total"`
	Items    []openAPIUsageLogItem `json:"items"`
}

type openAPIUsageView struct {
	log          *model.Log
	requestID    string
	apiKeyID     string
	startedAtMs  int64
	finishedAtMs int64
	other        map[string]any
}

type openAPIUsageFilters struct {
	models map[string]struct{}
	keyIDs map[string]struct{}
}

func openAPIUsageError(c *gin.Context, status, code int, message string) {
	c.AbortWithStatusJSON(status, gin.H{
		"code":    code,
		"message": message,
		"data":    nil,
	})
}

func openAPIUsageSuccess(c *gin.Context, data openAPIUsageLogData) {
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data":    data,
	})
}

// authenticateOpenAPIUsage accepts only the system's scoped personal access
// token, never a relay/inference key. The token must have usage:read.
func authenticateOpenAPIUsage(c *gin.Context) (*model.UserAccessToken, *model.UserBase, bool) {
	raw := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(raw, "Bearer ") {
		c.Header("WWW-Authenticate", "Bearer")
		openAPIUsageError(c, http.StatusUnauthorized, 40101, "unauthorized")
		return nil, nil, false
	}
	key := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	if key == "" || !strings.HasPrefix(key, model.AccessTokenPrefix) {
		c.Header("WWW-Authenticate", "Bearer")
		openAPIUsageError(c, http.StatusUnauthorized, 40101, "unauthorized")
		return nil, nil, false
	}

	token, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(key))
	if err != nil {
		common.SysError(common.LogText("openapi usage token lookup failed: %s", err.Error()))
		openAPIUsageError(c, http.StatusInternalServerError, 50001, "internal error")
		return nil, nil, false
	}
	if token == nil || token.Expired(common.GetTimestamp()) {
		c.Header("WWW-Authenticate", "Bearer")
		openAPIUsageError(c, http.StatusUnauthorized, 40101, "unauthorized")
		return nil, nil, false
	}
	if !service.AccessTokenScopeGranted(token.GetScopes(), "usage:read") {
		openAPIUsageError(c, http.StatusForbidden, 40301, "forbidden")
		return nil, nil, false
	}
	user, err := model.GetUserCache(token.UserId)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled {
		c.Header("WWW-Authenticate", "Bearer")
		openAPIUsageError(c, http.StatusUnauthorized, 40101, "unauthorized")
		return nil, nil, false
	}
	return token, user, true
}

func parseOpenAPIUsageTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339,
	}
	var lastErr error
	for _, layout := range layouts {
		var parsed time.Time
		var err error
		if strings.Contains(layout, "Z07:00") {
			parsed, err = time.Parse(layout, value)
		} else {
			parsed, err = time.ParseInLocation(layout, value, openAPILocation)
		}
		if err == nil {
			return parsed, nil
		}
		lastErr = err
	}
	return time.Time{}, lastErr
}

func formatOpenAPIUsageTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.Unix(ms/1000, (ms%1000)*int64(time.Millisecond)).In(openAPILocation).Format("2006-01-02 15:04:05.000")
}

func openAPIInt64(value any) int64 {
	switch v := value.(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case float64:
		return int64(v)
	case float32:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	default:
		return 0
	}
}

func openAPIFloat64(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case string:
		n, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return n
	default:
		return 0
	}
}

func openAPIString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	default:
		return ""
	}
}

func openAPIMap(value any) map[string]any {
	if v, ok := value.(map[string]any); ok {
		return v
	}
	return nil
}

func openAPIAPIKeyID(tokenID int) string {
	if tokenID <= 0 {
		return ""
	}
	sum := sha256.Sum256([]byte("new-api-openapi-key:" + strconv.Itoa(tokenID)))
	return "key_" + hex.EncodeToString(sum[:8])
}

func splitOpenAPIList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func allowOpenAPIUsage(tokenID int) (func(), bool) {
	select {
	case openAPIUsageGlobalSem <- struct{}{}:
	default:
		return nil, false
	}
	now := time.Now()
	openAPIUsageRateMu.Lock()
	state := openAPIUsageRate[tokenID]
	if state == nil {
		state = &openAPIRateState{}
		openAPIUsageRate[tokenID] = state
	}
	if state.active || (!state.last.IsZero() && now.Sub(state.last) < openAPIUsagePerKeyInterval) {
		openAPIUsageRateMu.Unlock()
		<-openAPIUsageGlobalSem
		return nil, false
	}
	state.active = true
	state.last = now
	openAPIUsageRateMu.Unlock()
	release := func() {
		openAPIUsageRateMu.Lock()
		state.active = false
		openAPIUsageRateMu.Unlock()
		<-openAPIUsageGlobalSem
	}
	return release, true
}

func openAPIUsageRequestIDExistsForOther(c context.Context, requestID string, userID int) (bool, error) {
	if strings.TrimSpace(requestID) == "" {
		return false, nil
	}
	db := model.OpenAPIUsageStore()
	if db == nil {
		return false, fmt.Errorf("usage database is not initialized")
	}
	var count int64
	err := db.WithContext(c).Model(&model.Log{}).
		Where("request_id = ? AND user_id <> ?", requestID, userID).
		Count(&count).Error
	return count > 0, err
}

func openAPIUsageUserKeyIDs(c context.Context, userID int) (map[string]struct{}, error) {
	if model.DB == nil {
		return nil, fmt.Errorf("database is not initialized")
	}
	var tokens []model.Token
	if err := model.DB.WithContext(c).Where("user_id = ?", userID).Find(&tokens).Error; err != nil {
		return nil, err
	}
	result := make(map[string]struct{}, len(tokens))
	for _, token := range tokens {
		if token.Id > 0 {
			result[openAPIAPIKeyID(token.Id)] = struct{}{}
		}
	}
	return result, nil
}

func loadOpenAPIUsageViews(c context.Context, userID int, start, end int64, requestID string) ([]openAPIUsageView, error) {
	db := model.OpenAPIUsageStore()
	if db == nil {
		return nil, fmt.Errorf("usage database is not initialized")
	}
	var rows []model.Log
	query := db.WithContext(c).Model(&model.Log{}).
		Where("user_id = ?", userID).
		Where("type IN (?)", []int{model.LogTypeConsume, model.LogTypeError}).
		Where("created_at >= ? AND created_at < ?", start-openAPIUsageLookbackSeconds, end+openAPIUsageLookbackSeconds)
	if strings.TrimSpace(requestID) != "" {
		query = query.Where("request_id = ?", requestID)
	}
	if err := query.Order("created_at ASC").Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}

	views := make([]openAPIUsageView, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		other := map[string]any{}
		if strings.TrimSpace(row.Other) != "" {
			_ = common.Unmarshal([]byte(row.Other), &other)
		}
		startedAtMs := openAPIInt64(other["started_at_ms"])
		if startedAtMs <= 0 {
			startedAtMs = row.CreatedAt * 1000
			if row.UseTime > 0 {
				startedAtMs -= int64(row.UseTime) * 1000
			}
		}
		if startedAtMs <= 0 {
			startedAtMs = row.CreatedAt * 1000
		}
		finishedAtMs := openAPIInt64(other["finished_at_ms"])
		if finishedAtMs <= 0 {
			finishedAtMs = row.CreatedAt * 1000
		}
		requestIDValue := strings.TrimSpace(row.RequestId)
		if requestIDValue == "" {
			requestIDValue = fmt.Sprintf("req_%d", row.Id)
		}
		views = append(views, openAPIUsageView{
			log:          row,
			requestID:    requestIDValue,
			apiKeyID:     openAPIAPIKeyID(row.TokenId),
			startedAtMs:  startedAtMs,
			finishedAtMs: finishedAtMs,
			other:        other,
		})
	}
	return views, nil
}

func openAPIUsageViewDiscount(view openAPIUsageView) float64 {
	if discounts := openAPIMap(view.other["user_discounts"]); discounts != nil {
		if ratio := openAPIFloat64(discounts["ratio"]); ratio > 0 {
			return ratio
		}
	}
	return 1
}

func openAPIUsageViewEndReason(view openAPIUsageView) string {
	if streamStatus := openAPIMap(view.other["stream_status"]); streamStatus != nil {
		if reason := openAPIString(streamStatus["end_reason"]); reason != "" {
			return reason
		}
	}
	return openAPIString(view.other["end_reason"])
}

func openAPIUsageViewClientIP(view openAPIUsageView) string {
	if ip := openAPIString(view.other["client_ip"]); ip != "" {
		return ip
	}
	return view.log.Ip
}

func openAPIUsageViewCacheTokens(view openAPIUsageView, keys ...string) int64 {
	for _, key := range keys {
		if value := openAPIInt64(view.other[key]); value > 0 {
			return value
		}
	}
	return 0
}

func dedupeOpenAPIUsageViews(views []openAPIUsageView) []openAPIUsageView {
	selected := make(map[string]openAPIUsageView, len(views))
	for _, view := range views {
		key := view.requestID
		previous, exists := selected[key]
		if !exists {
			selected[key] = view
			continue
		}
		// A request that first failed and then succeeded is one finished request.
		// Prefer the consume row, then the newest row.
		if view.log.Type == model.LogTypeConsume && previous.log.Type != model.LogTypeConsume {
			selected[key] = view
			continue
		}
		if view.log.Type == previous.log.Type && view.log.Id > previous.log.Id {
			selected[key] = view
		}
	}
	result := make([]openAPIUsageView, 0, len(selected))
	for _, view := range selected {
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].startedAtMs != result[j].startedAtMs {
			return result[i].startedAtMs < result[j].startedAtMs
		}
		return result[i].requestID < result[j].requestID
	})
	return result
}

func buildOpenAPIUsageItem(view openAPIUsageView) openAPIUsageLogItem {
	quotaPerUnit := common.QuotaPerUnit
	if quotaPerUnit <= 0 {
		quotaPerUnit = 500000
	}
	cost := float64(view.log.Quota) / quotaPerUnit
	cost = math.Round(cost*1e6) / 1e6

	return openAPIUsageLogItem{
		RequestID:           view.requestID,
		APIKeyID:            view.apiKeyID,
		ModelName:           view.log.ModelName,
		IsStream:            view.log.IsStream,
		Discount:            openAPIUsageViewDiscount(view),
		StartedAt:           formatOpenAPIUsageTime(view.startedAtMs),
		FinishedAt:          formatOpenAPIUsageTime(view.finishedAtMs),
		EndReason:           openAPIUsageViewEndReason(view),
		ClientIP:            openAPIUsageViewClientIP(view),
		PromptTokens:        int64(view.log.PromptTokens),
		CompletionTokens:    int64(view.log.CompletionTokens),
		CacheReadTokens:     openAPIUsageViewCacheTokens(view, "cache_read_tokens", "cache_tokens"),
		CacheWrite5mTokens:  openAPIUsageViewCacheTokens(view, "cache_write_5m_tokens", "cache_creation_5m_tokens"),
		CacheWrite1hTokens:  openAPIUsageViewCacheTokens(view, "cache_write_1h_tokens", "cache_creation_1h_tokens"),
		CacheWrite30mTokens: openAPIUsageViewCacheTokens(view, "cache_write_30m_tokens", "cache_creation_30m_tokens"),
		CacheWrite12hTokens: openAPIUsageViewCacheTokens(view, "cache_write_12h_tokens", "cache_creation_12h_tokens"),
		CacheWriteTokens:    openAPIUsageViewCacheTokens(view, "cache_write_tokens", "cache_creation_tokens"),
		Currency:            1,
		Cost:                cost,
	}
}

// GetOpenAPIUsageLogs is GET /openapi/v1/logs. It is a read-only, self-scoped
// reporting endpoint: one query may cover at most 24 hours and one page may
// contain at most 1,000 records.
func GetOpenAPIUsageLogs(c *gin.Context) {
	token, user, ok := authenticateOpenAPIUsage(c)
	if !ok {
		return
	}

	startRaw := strings.TrimSpace(c.Query("start_time"))
	endRaw := strings.TrimSpace(c.Query("end_time"))
	if startRaw == "" || endRaw == "" {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	start, err := parseOpenAPIUsageTime(startRaw)
	if err != nil {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	end, err := parseOpenAPIUsageTime(endRaw)
	if err != nil {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	if !end.After(start) {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	if end.Sub(start) > time.Duration(openAPIUsageMaxRangeSeconds)*time.Second {
		openAPIUsageError(c, http.StatusBadRequest, 40002, "time range exceeded")
		return
	}

	page := 1
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > 1000000 {
			openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
			return
		}
	}
	pageSize := 100
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		pageSize, err = strconv.Atoi(raw)
		if err != nil || pageSize < 1 || pageSize > openAPIUsageMaxPageSize {
			openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
			return
		}
	}

	modelNames := splitOpenAPIList(c.Query("model_name"))
	if len(modelNames) > 50 {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	keyIDs := splitOpenAPIList(c.Query("api_key_id"))
	if len(keyIDs) > 100 {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}
	requestID := strings.TrimSpace(c.Query("request_id"))
	if requestID != "" && len(requestID) > 128 {
		openAPIUsageError(c, http.StatusBadRequest, 40001, "invalid parameter")
		return
	}

	release, ok := allowOpenAPIUsage(token.Id)
	if !ok {
		openAPIUsageError(c, http.StatusTooManyRequests, 42901, "rate limited")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(c.Request.Context(), openAPIUsageQueryTimeout)
	defer cancel()

	if requestID != "" {
		exists, err := openAPIUsageRequestIDExistsForOther(ctx, requestID, user.Id)
		if err != nil {
			common.SysError(common.LogText("openapi usage request lookup failed: %s", err.Error()))
			openAPIUsageError(c, http.StatusInternalServerError, 50001, "internal error")
			return
		}
		if exists {
			openAPIUsageError(c, http.StatusForbidden, 40301, "forbidden")
			return
		}
	}

	filters := openAPIUsageFilters{}
	if len(modelNames) > 0 {
		filters.models = make(map[string]struct{}, len(modelNames))
		for _, name := range modelNames {
			filters.models[name] = struct{}{}
		}
	}
	if len(keyIDs) > 0 {
		owned, err := openAPIUsageUserKeyIDs(ctx, user.Id)
		if err != nil {
			common.SysError(common.LogText("openapi usage key lookup failed: %s", err.Error()))
			openAPIUsageError(c, http.StatusInternalServerError, 50001, "internal error")
			return
		}
		filters.keyIDs = make(map[string]struct{}, len(keyIDs))
		for _, keyID := range keyIDs {
			if _, ok := owned[keyID]; !ok {
				openAPIUsageError(c, http.StatusForbidden, 40301, "forbidden")
				return
			}
			filters.keyIDs[keyID] = struct{}{}
		}
	}

	views, err := loadOpenAPIUsageViews(ctx, user.Id, start.Unix(), end.Unix(), requestID)
	if err != nil {
		if ctx.Err() != nil {
			common.SysError(common.LogText("openapi usage query timed out for user %d", user.Id))
		} else {
			common.SysError(common.LogText("openapi usage query failed: %s", err.Error()))
		}
		openAPIUsageError(c, http.StatusInternalServerError, 50001, "internal error")
		return
	}
	views = dedupeOpenAPIUsageViews(views)

	startMs := start.UnixMilli()
	endMs := end.UnixMilli()
	filtered := make([]openAPIUsageView, 0, len(views))
	for _, view := range views {
		if view.startedAtMs < startMs || view.startedAtMs >= endMs {
			continue
		}
		if filters.models != nil {
			if _, ok := filters.models[view.log.ModelName]; !ok {
				continue
			}
		}
		if filters.keyIDs != nil {
			if _, ok := filters.keyIDs[view.apiKeyID]; !ok {
				continue
			}
		}
		filtered = append(filtered, view)
	}

	total := len(filtered)
	startIndex := (page - 1) * pageSize
	items := make([]openAPIUsageLogItem, 0)
	if startIndex < total {
		finish := startIndex + pageSize
		if finish > total {
			finish = total
		}
		for _, view := range filtered[startIndex:finish] {
			items = append(items, buildOpenAPIUsageItem(view))
		}
	}

	openAPIUsageSuccess(c, openAPIUsageLogData{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		Items:    items,
	})
}
