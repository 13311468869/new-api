package controller

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// bailianKeyRequest 是新增/编辑官方 Key 的请求体。
type bailianKeyRequest struct {
	KeyId            string             `json:"key_id"`
	Provider         string             `json:"provider"`
	Note             string             `json:"note"`
	Budget           float64            `json:"budget"`
	ModelDiscounts   map[string]float64 `json:"model_discounts"`
	UpdatedTime      int64              `json:"updated_time"`
	ApiKey           string             `json:"api_key"`
	UpdateAuth       bool               `json:"update_auth"`
	SyncDisabled     bool               `json:"sync_disabled"`
	RestrictModels   bool               `json:"restrict_models"`
	AccessIps        []string           `json:"access_ips"`
	AccessibleModels []string           `json:"accessible_models"`
}

// GetBailianOverview 返回某账期的官方 Key 消费总览。
func GetBailianOverview(c *gin.Context) {
	month := c.Query("month")
	force := c.Query("refresh") == "1"
	overview, err := service.BuildBailianOverview(month, force)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, overview)
}

// GetBailianSettings 返回阿里云账单 AK 配置（密钥不回显）。
func GetBailianSettings(c *gin.Context) {
	creds := service.LoadBailianCredentials()
	common.ApiSuccess(c, gin.H{
		"access_key_id":          creds.AccessKeyId,
		"has_access_key":         creds.AccessKeyId != "" && creds.AccessKeySecret != "",
		"access_key_secret_mask": maskBailianSecret(creds.AccessKeySecret),
	})
}

// UpdateBailianSettings 保存阿里云账单 AK 配置。
func UpdateBailianSettings(c *gin.Context) {
	var req service.BailianCredentials
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := service.SaveBailianCredentials(req); err != nil {
		common.ApiError(c, err)
		return
	}
	service.InvalidateBailianBillCache()
	common.ApiSuccess(c, gin.H{"success": true})
}

// UpsertBailianKey 新增或更新一个官方 Key。
func UpsertBailianKey(c *gin.Context) {
	var req bailianKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.ValidateBailianKeyId(req.KeyId); err != nil {
		common.ApiError(c, err)
		return
	}

	keyId := strings.TrimSpace(req.KeyId)
	existing, err := model.GetBailianApiKey(keyId)
	if err != nil {
		existing = nil
	}

	discounts, err := model.EncodeBailianModelDiscounts(req.ModelDiscounts)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	key := &model.BailianApiKey{
		KeyId:          keyId,
		Note:           req.Note,
		Budget:         req.Budget,
		UpdatedTime:    req.UpdatedTime,
		ModelDiscounts: discounts,
		Provider:       model.NormalizeBailianProvider(req.Provider),
		SyncDisabled:   req.SyncDisabled,
	}
	if existing != nil {
		key.UpdatedTime = existing.UpdatedTime
		key.ApiKey = existing.ApiKey
		key.ApiDescription = existing.ApiDescription
		key.WorkspaceName = existing.WorkspaceName
		key.Disabled = existing.Disabled
		key.SyncError = existing.SyncError
		key.Provider = existing.Provider
		if !req.UpdateAuth {
			// 未开启「更新明文 Key」时保留原 Key。
			key.ApiKey = existing.ApiKey
		}
	}
	if req.UpdateAuth && strings.TrimSpace(req.ApiKey) != "" {
		key.ApiKey = strings.TrimSpace(req.ApiKey)
	}
	if key.UpdatedTime == 0 {
		key.UpdatedTime = common.GetTimestamp()
	}

	if err := model.SaveBailianApiKey(key); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"key_id":    key.KeyId,
		"has_key":   strings.TrimSpace(key.ApiKey) != "",
		"created":   existing == nil,
		"sync_hint": "",
	})
}

// DeleteBailianKey 删除一个官方 Key。
func DeleteBailianKey(c *gin.Context) {
	keyId := strings.TrimSpace(c.Param("key_id"))
	if err := model.DeleteBailianApiKey(keyId); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"success": true})
}

// ImportBailianKeys 批量导入官方 Key。
func ImportBailianKeys(c *gin.Context) {
	var req struct {
		Items []bailianKeyRequest `json:"items"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	imported := 0
	for index := range req.Items {
		entry := req.Items[index]
		if err := model.ValidateBailianKeyId(entry.KeyId); err != nil {
			continue
		}
		discounts, err := model.EncodeBailianModelDiscounts(entry.ModelDiscounts)
		if err != nil {
			continue
		}
		key := &model.BailianApiKey{
			KeyId:          strings.TrimSpace(entry.KeyId),
			Note:           entry.Note,
			Budget:         entry.Budget,
			ModelDiscounts: discounts,
			Provider:       model.NormalizeBailianProvider(entry.Provider),
			ApiKey:         strings.TrimSpace(entry.ApiKey),
			SyncDisabled:   entry.SyncDisabled,
			UpdatedTime:    common.GetTimestamp(),
		}
		if err := model.SaveBailianApiKey(key); err != nil {
			continue
		}
		imported++
	}
	common.ApiSuccess(c, gin.H{"imported": imported, "total": len(req.Items)})
}

// GetBailianKeyOptions 返回任务日志筛选用的 Key 下拉选项。
func GetBailianKeyOptions(c *gin.Context) {
	keys, err := model.GetBailianApiKeys()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(keys))
	for index := range keys {
		items = append(items, gin.H{
			"key_id":   keys[index].KeyId,
			"provider": model.NormalizeBailianProvider(keys[index].Provider),
			"note":     keys[index].Note,
			"has_key":  strings.TrimSpace(keys[index].ApiKey) != "",
		})
	}
	common.ApiSuccess(c, gin.H{"items": items})
}

// GetBailianTasks 分页返回官方 Key 的任务日志。
func GetBailianTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	filter := model.BailianTaskFilter{
		KeyId:    c.Query("key_id"),
		Status:   c.Query("status"),
		Search:   c.Query("search"),
		Page:     page,
		PageSize: pageSize,
	}
	result, err := model.ListBailianTaskLogs(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(result.Items))
	for index := range result.Items {
		task := result.Items[index]
		usage := model.ParseBailianTaskUsage(task.UsageRaw)
		items = append(items, gin.H{
			"task_id":        task.TaskId,
			"request_id":     task.RequestId,
			"key_id":         task.KeyId,
			"model":          task.Model,
			"resolution":     usage.Resolution,
			"aspect_ratio":   usage.AspectRatio,
			"fps":            usage.Fps,
			"input_seconds":  usage.InputSeconds,
			"output_seconds": usage.OutputSeconds,
			"status":         task.Status,
			"submit_time":    task.SubmitTime,
			"end_time":       task.EndTime,
			"amount":         usage.Amount,
			"original":       usage.Original,
			"customer_price": usage.CustomerPrice,
			"discount":       usage.Discount,
			"collected_at":   usage.CollectedAt,
		})
	}
	common.ApiSuccess(c, gin.H{"total": result.Total, "items": items})
}

func maskBailianSecret(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= 6 {
		return strings.Repeat("*", len(secret))
	}
	return secret[:2] + strings.Repeat("*", len(secret)-4) + secret[len(secret)-2:]
}
