package model

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

const (
	ChannelCostModeRatio = "ratio"
	ChannelCostModePrice = "price"
	ChannelCostWildcard  = "*"
)

// ChannelModelCost 记录「渠道 × 模型」维度的上游进价。
// 同一渠道内不同模型进价不同，因此成本必须落在这张表上，而不是渠道字段里。
type ChannelModelCost struct {
	Id          int     `json:"id"`
	ChannelId   int     `json:"channel_id" gorm:"uniqueIndex:idx_channel_model_cost,priority:1"`
	ModelName   string  `json:"model_name" gorm:"size:191;uniqueIndex:idx_channel_model_cost,priority:2"`
	CostMode    string  `json:"cost_mode" gorm:"size:16;default:'ratio'"` // ratio=按官方价打折, price=按绝对单价
	CostRatio   float64 `json:"cost_ratio" gorm:"default:0"`              // ratio 模式：进价折扣，0.55 表示官方价 5.5 折
	InputPrice  float64 `json:"input_price" gorm:"default:0"`             // price 模式：$ / 1M input tokens
	OutputPrice float64 `json:"output_price" gorm:"default:0"`            // price 模式：$ / 1M output tokens
	Remark      string  `json:"remark" gorm:"size:255;default:''"`
	UpdatedTime int64   `json:"updated_time" gorm:"bigint;default:0"`
}

func (ChannelModelCost) TableName() string {
	return "channel_model_costs"
}

func normalizeChannelModelCost(c *ChannelModelCost) error {
	if c == nil {
		return errors.New("成本配置为空")
	}
	if c.ChannelId <= 0 {
		return errors.New("渠道 ID 无效")
	}
	if c.ModelName == "" {
		c.ModelName = ChannelCostWildcard
	}
	if c.CostMode == "" {
		c.CostMode = ChannelCostModeRatio
	}
	if c.CostMode != ChannelCostModeRatio && c.CostMode != ChannelCostModePrice {
		return errors.New("成本模式只能是 ratio 或 price")
	}
	if c.CostRatio < 0 {
		return errors.New("进价折扣不能为负数")
	}
	if c.InputPrice < 0 || c.OutputPrice < 0 {
		return errors.New("进价单价不能为负数")
	}
	if len([]rune(c.Remark)) > 255 {
		c.Remark = string([]rune(c.Remark)[:255])
	}
	c.UpdatedTime = time.Now().Unix()
	return nil
}

// UpsertChannelModelCost 同一渠道同一模型只保留一条配置。
func UpsertChannelModelCost(c *ChannelModelCost) error {
	if err := normalizeChannelModelCost(c); err != nil {
		return err
	}
	var existing ChannelModelCost
	err := DB.Where("channel_id = ? AND model_name = ?", c.ChannelId, c.ModelName).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DB.Create(c).Error
	}
	if err != nil {
		return err
	}
	existing.CostMode = c.CostMode
	existing.CostRatio = c.CostRatio
	existing.InputPrice = c.InputPrice
	existing.OutputPrice = c.OutputPrice
	existing.Remark = c.Remark
	existing.UpdatedTime = c.UpdatedTime
	c.Id = existing.Id
	return DB.Save(&existing).Error
}

func GetChannelModelCosts(channelId int) ([]ChannelModelCost, error) {
	var items []ChannelModelCost
	query := DB.Order("channel_id asc, model_name asc")
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	err := query.Find(&items).Error
	return items, err
}

func DeleteChannelModelCost(channelId int, modelName string) error {
	if channelId <= 0 || modelName == "" {
		return errors.New("参数无效")
	}
	return DB.Where("channel_id = ? AND model_name = ?", channelId, modelName).
		Delete(&ChannelModelCost{}).Error
}

// GetChannelModelCostFor 精确模型优先，其次回退到该渠道的 * 通配配置。
// 用 Find + RowsAffected 而不是 First，避免每次查不到都往日志里写 record not found。
func GetChannelModelCostFor(channelId int, modelName string) (*ChannelModelCost, bool) {
	var exact ChannelModelCost
	if err := DB.Where("channel_id = ? AND model_name = ?", channelId, modelName).
		Limit(1).Find(&exact).Error; err == nil && exact.Id > 0 {
		return &exact, true
	}
	var wildcard ChannelModelCost
	if err := DB.Where("channel_id = ? AND model_name = ?", channelId, ChannelCostWildcard).
		Limit(1).Find(&wildcard).Error; err == nil && wildcard.Id > 0 {
		return &wildcard, true
	}
	return nil, false
}
