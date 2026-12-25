package model

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"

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
	// EffectiveTime 是这条进价的生效起点（unix 秒）。
	// 0 表示升级前的存量配置：没有明确生效时间，按「一直生效」处理，避免改写历史月份成本。
	EffectiveTime int64 `json:"effective_time" gorm:"bigint;default:0"`
	UpdatedTime   int64 `json:"updated_time" gorm:"bigint;default:0"`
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
	if c.EffectiveTime < 0 {
		return errors.New("生效时间无效")
	}
	if len([]rune(c.Remark)) > 255 {
		c.Remark = string([]rune(c.Remark)[:255])
	}
	c.UpdatedTime = time.Now().Unix()
	return nil
}

// UpsertChannelModelCost 同一渠道同一模型只保留一条「当前/最新」配置；
// 更早的配置按生效时间留档到 channel_model_cost_histories，供毛利按时间段回算。
//
// 生效时间规则：
//   - 不填生效时间：按「立即生效」处理；存量 effective_time=0 被编辑后自然转成正式版本；
//   - 新生效时间早于当前生效时间：拒绝，避免把时间线倒序写乱；
//   - 生效时间没变：同一版本内修正价格/备注，不重复写历史。
func UpsertChannelModelCost(c *ChannelModelCost) error {
	if err := normalizeChannelModelCost(c); err != nil {
		return err
	}
	now := c.UpdatedTime
	var existing ChannelModelCost
	err := DB.Where("channel_id = ? AND model_name = ?", c.ChannelId, c.ModelName).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if c.EffectiveTime <= 0 {
			c.EffectiveTime = now
		}
		return DB.Create(c).Error
	}
	if err != nil {
		return err
	}

	oldEffective := existing.EffectiveTime
	newEffective := c.EffectiveTime
	if newEffective <= 0 {
		// 不填生效时间按「立即生效」处理；存量 effective_time=0 被编辑后
		// 会自然转成有生效时间的正式版本。
		newEffective = now
	}
	if oldEffective > 0 && newEffective > 0 && newEffective < oldEffective {
		return errors.New("生效时间不能早于当前配置的生效时间")
	}
	// 当前配置可能已经被历史地“倒挂”保存过；保存新版本时也要挡住更早的生效时间，
	// 否则等于用一条旧时间覆盖掉已经存在的晚版本，报表会静默按旧价算。
	if newEffective > 0 {
		var latestHistory ChannelModelCostHistory
		if err := DB.Where("channel_id = ? AND model_name = ?", c.ChannelId, c.ModelName).
			Order("effective_time DESC, id DESC").
			Limit(1).
			Find(&latestHistory).Error; err == nil &&
			latestHistory.Id > 0 && newEffective < latestHistory.EffectiveTime {
			return errors.New("生效时间不能早于历史版本的生效时间")
		}
	}

	// 生效时间变了才留档；同一生效时间下改价格视为修正这一版，不重复写历史。
	if oldEffective != newEffective {
		recordChannelModelCostHistory(&existing)
	}
	existing.CostMode = c.CostMode
	existing.CostRatio = c.CostRatio
	existing.InputPrice = c.InputPrice
	existing.OutputPrice = c.OutputPrice
	existing.Remark = c.Remark
	existing.EffectiveTime = newEffective
	existing.UpdatedTime = c.UpdatedTime
	c.Id = existing.Id
	c.EffectiveTime = newEffective
	c.UpdatedTime = existing.UpdatedTime
	return DB.Save(&existing).Error
}

// ChannelModelCostHistory 记录一次进价配置的变更快照。
//
// 表 channel_model_cost_histories 在 ai 版里就已经存在，所以这里刻意不把它加进
// AutoMigrate：线上表结构是既成事实，由运行时读写，启动时不去改它。
type ChannelModelCostHistory struct {
	Id            int64   `json:"id" gorm:"primaryKey"`
	ChannelId     int     `json:"channel_id"`
	ModelName     string  `json:"model_name"`
	CostMode      string  `json:"cost_mode"`
	CostRatio     float64 `json:"cost_ratio"`
	InputPrice    float64 `json:"input_price"`
	OutputPrice   float64 `json:"output_price"`
	Remark        string  `json:"remark"`
	EffectiveTime int64   `json:"effective_time"`
	CreatedTime   int64   `json:"created_time"`
}

func (ChannelModelCostHistory) TableName() string {
	return "channel_model_cost_histories"
}

// recordChannelModelCostHistory 把即将被覆盖的旧配置写进历史表。
// 写失败只记日志：历史是附加信息，不能因为它把进价保存挡住。
func recordChannelModelCostHistory(prev *ChannelModelCost) {
	if prev == nil || prev.Id <= 0 {
		return
	}
	entry := &ChannelModelCostHistory{
		ChannelId:     prev.ChannelId,
		ModelName:     prev.ModelName,
		CostMode:      prev.CostMode,
		CostRatio:     prev.CostRatio,
		InputPrice:    prev.InputPrice,
		OutputPrice:   prev.OutputPrice,
		Remark:        prev.Remark,
		EffectiveTime: prev.EffectiveTime,
		CreatedTime:   common.GetTimestamp(),
	}
	if err := DB.Create(entry).Error; err != nil {
		common.SysError(common.LogText("进价历史写入失败 channel=%d model=%s: %v", prev.ChannelId, prev.ModelName, err))
	}
}

// ListChannelModelCostHistories 返回某个「渠道 × 模型」的进价变更历史，新的在前。
func ListChannelModelCostHistories(channelId int, modelName string) ([]ChannelModelCostHistory, error) {
	if channelId <= 0 || modelName == "" {
		return nil, errors.New("参数无效")
	}
	items := make([]ChannelModelCostHistory, 0, 16)
	err := DB.Where("channel_id = ? AND model_name = ?", channelId, modelName).
		Order("effective_time DESC, id DESC").
		Limit(200).
		Find(&items).Error
	return items, err
}

// ListAllChannelModelCostHistories 一次读出全部历史版本，供毛利跑批按时间段回算。
// 历史表本身不大；按渠道/模型/生效时间排序，方便调用方构建时间线。
func ListAllChannelModelCostHistories() ([]ChannelModelCostHistory, error) {
	items := make([]ChannelModelCostHistory, 0, 64)
	err := DB.Order("channel_id asc, model_name asc, effective_time asc, id asc").
		Find(&items).Error
	return items, err
}

// DeleteChannelModelCostHistory 删掉一条历史快照。
func DeleteChannelModelCostHistory(id int64) error {
	if id <= 0 {
		return errors.New("历史记录 ID 无效")
	}
	return DB.Where("id = ?", id).Delete(&ChannelModelCostHistory{}).Error
}

// UpdateChannelModelCostHistory 只修正一条历史快照的审计字段，
// 不会改动当前生效的进价配置，也不影响报表成本口径。
func UpdateChannelModelCostHistory(id int64, req *ChannelModelCostHistory) (*ChannelModelCostHistory, error) {
	if id <= 0 || req == nil {
		return nil, errors.New("历史记录 ID 无效")
	}
	var existing ChannelModelCostHistory
	if err := DB.Where("id = ?", id).Limit(1).Find(&existing).Error; err != nil {
		return nil, err
	}
	if existing.Id == 0 {
		return nil, errors.New("历史记录不存在")
	}
	if req.CostMode != ChannelCostModeRatio && req.CostMode != ChannelCostModePrice {
		return nil, errors.New("成本模式只能是 ratio 或 price")
	}
	if req.EffectiveTime <= 0 {
		return nil, errors.New("生效时间无效")
	}
	if req.CostRatio < 0 || req.InputPrice < 0 || req.OutputPrice < 0 {
		return nil, errors.New("进价不能为负数")
	}
	remark := strings.TrimSpace(req.Remark)
	if len([]rune(remark)) > 255 {
		remark = string([]rune(remark)[:255])
	}

	existing.CostMode = req.CostMode
	existing.CostRatio = req.CostRatio
	existing.InputPrice = req.InputPrice
	existing.OutputPrice = req.OutputPrice
	existing.Remark = remark
	existing.EffectiveTime = req.EffectiveTime
	if err := DB.Save(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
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
