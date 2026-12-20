package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// DiscountItemWildcard 模型名通配："*" 表示该客户所有模型的默认倍率。
const DiscountItemWildcard = "*"

// UserModelDiscount 客户在某个模型上的专属倍率配置。
// ModelName 支持传 "*"，表示该客户所有模型的默认倍率。
//
// DiscountRatio 是作用在最终价格上的客户倍率，口径与分组倍率一致：
//   - 1 表示原价；
//   - 0.8 表示 8 折；
//   - 0 表示免费；
//   - 取值被限制在 [0, 1]，不允许加价。
//
// 历史版本曾有输入/输出/缓存/图片/音频/按次六个分项折扣列，这些列仍保留在
// 数据库表里，但代码不再读写；新逻辑只使用 DiscountRatio。
type UserModelDiscount struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId    int    `json:"user_id" gorm:"not null;uniqueIndex:idx_user_model_discount"`
	ModelName string `json:"model_name" gorm:"type:varchar(255);not null;uniqueIndex:idx_user_model_discount"`

	DiscountRatio float64 `json:"discount_ratio" gorm:"type:double;not null;default:1"`

	// ChannelId 是该客户在这个模型上指定的渠道，0 表示不指定、走默认优先级。
	ChannelId int `json:"channel_id" gorm:"not null;default:0"`

	// ChannelFallback 决定指定渠道不可用时是否允许降级。
	// false（默认）表示锁定：渠道停用、缺少线路或不满足约束时直接报错，不换渠道；
	// true 表示允许降级：此时回退到按优先级/分组的默认选渠道。
	ChannelFallback bool `json:"channel_fallback" gorm:"not null;default:false"`

	// Remark 是展示给客户的备注（如「限时 8 折」「代理价」），仅用于展示。
	Remark string `json:"remark" gorm:"type:varchar(255)"`

	Enabled   bool  `json:"enabled" gorm:"not null;default:true"`
	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (UserModelDiscount) TableName() string {
	return "user_model_discounts"
}

// normalizeUserModelDiscount 规范一条倍率配置，返回可写入的副本。
func normalizeUserModelDiscount(userId int, row UserModelDiscount) (UserModelDiscount, error) {
	name := strings.TrimSpace(row.ModelName)
	if name == "" {
		return UserModelDiscount{}, errors.New("model name cannot be empty")
	}
	row.UserId = userId
	row.ModelName = name
	row.DiscountRatio = clampDiscountRatio(row.DiscountRatio)
	if row.ChannelId < 0 {
		row.ChannelId = 0
	}
	row.Remark = strings.TrimSpace(row.Remark)
	if len([]rune(row.Remark)) > 255 {
		row.Remark = string([]rune(row.Remark)[:255])
	}
	return row, nil
}

// clampDiscountRatio 把客户倍率规范到 [0, 1]：负数按免费处理，大于 1 压回原价。
func clampDiscountRatio(ratio float64) float64 {
	if ratio <= 0 {
		return 0
	}
	if ratio > 1 {
		return 1
	}
	return ratio
}

func ListUserModelDiscounts(userId int) ([]UserModelDiscount, error) {
	var rows []UserModelDiscount
	err := DB.Where("user_id = ?", userId).Order("model_name ASC").Find(&rows).Error
	return rows, err
}

// ListEnabledUserModelDiscounts 返回全部启用中的倍率配置，供内存缓存加载。
func ListEnabledUserModelDiscounts() ([]UserModelDiscount, error) {
	var rows []UserModelDiscount
	err := DB.Where("enabled = ?", true).Find(&rows).Error
	return rows, err
}

// ReplaceUserModelDiscounts 用给定列表整体覆盖某个客户的倍率配置；
// 传空列表等于清空。倍率会被规范到 [0, 1]。
func ReplaceUserModelDiscounts(userId int, rows []UserModelDiscount) error {
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	normalized := make([]UserModelDiscount, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		item, err := normalizeUserModelDiscount(userId, row)
		if err != nil {
			return err
		}
		if _, ok := seen[item.ModelName]; ok {
			return errors.New("duplicated model name: " + item.ModelName)
		}
		seen[item.ModelName] = struct{}{}
		normalized = append(normalized, item)
	}

	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userId).Delete(&UserModelDiscount{}).Error; err != nil {
			return err
		}
		if len(normalized) == 0 {
			return nil
		}
		for i := range normalized {
			normalized[i].Enabled = true
			normalized[i].CreatedAt = now
			normalized[i].UpdatedAt = now
		}
		return tx.Create(&normalized).Error
	})
}

// BackfillLegacyDiscountRatio 把旧六分项折扣的存量行回填到新的单一倍率列。
// 旧列 discount_input 等仍物理保留在表中，但不再读写；回填以旧输入折扣为准。
// 该语句幂等：只有新列仍为默认值 1、且旧输入折扣不等于 1 的行才会被回填。
// 全新数据库没有旧列时直接跳过，避免启动报「列不存在」。
func BackfillLegacyDiscountRatio() error {
	cols, err := DB.Migrator().ColumnTypes(&UserModelDiscount{})
	if err != nil {
		return err
	}
	hasLegacy := false
	for _, col := range cols {
		if strings.EqualFold(col.Name(), "discount_input") {
			hasLegacy = true
			break
		}
	}
	if !hasLegacy {
		return nil
	}
	return DB.Exec(
		`UPDATE user_model_discounts SET discount_ratio = discount_input
		 WHERE discount_ratio = 1 AND discount_input IS NOT NULL AND discount_input <> 1`,
	).Error
}
