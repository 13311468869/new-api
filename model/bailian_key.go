package model

import (
	"errors"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// BailianApiKey 是「官方 Key 管理」里的一个官方 API Key 记录。
// 字段与线上既有表 bailian_api_keys 保持一致，避免破坏已有数据。
type BailianApiKey struct {
	KeyId          string  `json:"key_id" gorm:"primaryKey;size:64"`
	Note           string  `json:"note" gorm:"size:255;default:''"`
	Budget         float64 `json:"budget" gorm:"default:0"`
	UpdatedTime    int64   `json:"updated_time" gorm:"default:0"`
	ModelDiscounts string  `json:"-" gorm:"type:text"`
	ApiDescription string  `json:"api_description" gorm:"size:255;default:''"`
	WorkspaceName  string  `json:"workspace_name" gorm:"size:128;default:''"`
	Disabled       int     `json:"disabled" gorm:"default:0"`
	ApiKey         string  `json:"-" gorm:"size:255;default:''"`
	Provider       string  `json:"provider" gorm:"size:32;default:bailian;index"`
	SyncDisabled   bool    `json:"sync_disabled" gorm:"default:0"`
	SyncError      string  `json:"sync_error" gorm:"size:255;default:''"`
}

func (BailianApiKey) TableName() string {
	return "bailian_api_keys"
}

// IsDisabled 返回该 Key 是否被人工禁用。
func (k *BailianApiKey) IsDisabled() bool {
	return k.Disabled != 0
}

// NormalizeProvider 统一 provider 取值，空值回落百炼。
func NormalizeBailianProvider(provider string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return "bailian"
	}
	return p
}

// MaskBailianApiKey 把明文 Key 做掩码，只保留头尾少量字符。
func MaskBailianApiKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return strings.Repeat("*", len(key))
	}
	return key[:4] + strings.Repeat("*", len(key)-8) + key[len(key)-4:]
}

// ParseBailianModelDiscounts 解析模型折扣 JSON（形如 {"happywan":0.63}），
// 只有 (0,1] 区间的值才是有效折扣。
func ParseBailianModelDiscounts(raw string) map[string]float64 {
	result := make(map[string]float64)
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return result
	}
	var parsed map[string]float64
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return result
	}
	for modelName, ratio := range parsed {
		modelName = strings.TrimSpace(modelName)
		if modelName == "" || ratio <= 0 || ratio > 1 {
			continue
		}
		result[modelName] = ratio
	}
	return result
}

// EncodeBailianModelDiscounts 把折扣映射序列化为稳定顺序的 JSON。
func EncodeBailianModelDiscounts(discounts map[string]float64) (string, error) {
	if len(discounts) == 0 {
		return "{}", nil
	}
	names := make([]string, 0, len(discounts))
	for name, ratio := range discounts {
		name = strings.TrimSpace(name)
		if name == "" || ratio <= 0 || ratio > 1 {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "{}", nil
	}
	sort.Strings(names)
	normalized := make(map[string]float64, len(names))
	for _, name := range names {
		normalized[name] = discounts[name]
	}
	buf, err := common.Marshal(normalized)
	if err != nil {
		return "{}", err
	}
	return string(buf), nil
}

// ValidateBailianKeyId 校验自定义 Key ID（不是明文 Key）。
func ValidateBailianKeyId(keyId string) error {
	keyId = strings.TrimSpace(keyId)
	if keyId == "" {
		return errors.New("请填写 Key ID")
	}
	if len(keyId) > 64 {
		return errors.New("Key ID 最长 64 个字符")
	}
	if strings.HasPrefix(strings.ToLower(keyId), "sk-") {
		return errors.New("Key ID 是自定义标识（如 9483311、ali-acct2-01），不要填明文 Key")
	}
	for _, ch := range keyId {
		if ch < 0x20 || ch == 0x7f {
			return errors.New("Key ID 含有非法字符")
		}
	}
	return nil
}

// GetBailianApiKeys 读取全部官方 Key，按 Ledger 顺序（新建的在后）。
func GetBailianApiKeys() ([]BailianApiKey, error) {
	keys := make([]BailianApiKey, 0)
	err := DB.Order("updated_time asc").Find(&keys).Error
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// GetBailianApiKey 按 Key ID 读取单条记录。
func GetBailianApiKey(keyId string) (*BailianApiKey, error) {
	key := &BailianApiKey{}
	err := DB.Where("key_id = ?", keyId).First(key).Error
	if err != nil {
		return nil, err
	}
	return key, nil
}

// SaveBailianApiKey 新增或整体更新一条官方 Key。
func SaveBailianApiKey(key *BailianApiKey) error {
	if err := ValidateBailianKeyId(key.KeyId); err != nil {
		return err
	}
	key.KeyId = strings.TrimSpace(key.KeyId)
	key.Provider = NormalizeBailianProvider(key.Provider)
	key.ApiKey = strings.TrimSpace(key.ApiKey)
	key.Note = strings.TrimSpace(key.Note)
	return DB.Save(key).Error
}

// DeleteBailianApiKey 删除一条官方 Key（含其任务日志）。
func DeleteBailianApiKey(keyId string) error {
	keyId = strings.TrimSpace(keyId)
	if keyId == "" {
		return errors.New("缺少 Key ID")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("key_id = ?", keyId).Delete(&BailianApiKey{}).Error; err != nil {
			return err
		}
		return tx.Where("key_id = ?", keyId).Delete(&BailianTaskLog{}).Error
	})
}
