// Package userpricing 管理「客户专属倍率」的读取与缓存。
//
// 设计目标：官方核心代码只留极少接入点，其余逻辑集中在这里。
// 计费链路通过 GetDiscounts(userId, modelName) 拿到某个客户在某个模型上的
// 客户倍率，再由调用方乘到最终价格上（口径与分组倍率一致）。
package userpricing

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// Discounts 是某个客户在某个模型上的专属倍率，1 表示原价。
// Ratio ∈ [0, 1]：1 原价，0.8 八折，0 免费；不允许加价。
// ChannelId > 0 表示该客户在这个模型上指定了渠道，0 表示不指定。
type Discounts struct {
	Ratio     float64
	ChannelId int
	// ChannelFallback 表示指定渠道不可用时允许降级到其它渠道。
	// false = 锁定（报错），true = 允许降级；仅在 ChannelId > 0 时有意义。
	ChannelFallback bool
}

// NeutralDiscounts 表示完全不打折（原价）。
func NeutralDiscounts() Discounts {
	return Discounts{Ratio: 1}
}

// IsNeutral 判断是否原价，调用方可据此完全跳过倍率计算。
func (d Discounts) IsNeutral() bool {
	return d.Ratio == 1
}

// ApplyRatio 把客户倍率应用到给定价格（倍率/额度）上。
func (d Discounts) ApplyRatio(price float64) float64 {
	return price * d.Ratio
}

const cacheTTL = 60 * time.Second

var (
	mu       sync.RWMutex
	byUser   = map[int]map[string]Discounts{}
	loadedAt time.Time
	reloadMu sync.Mutex
)

// Reload 从数据库重新加载全部启用中的倍率。
func Reload() error {
	rows, err := model.ListEnabledUserModelDiscounts()
	if err != nil {
		return err
	}
	built := make(map[int]map[string]Discounts, len(rows))
	for _, row := range rows {
		models, ok := built[row.UserId]
		if !ok {
			models = map[string]Discounts{}
			built[row.UserId] = models
		}
		ratio := row.DiscountRatio
		if ratio <= 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		channelId := row.ChannelId
		if channelId < 0 {
			channelId = 0
		}
		models[row.ModelName] = Discounts{Ratio: ratio, ChannelId: channelId, ChannelFallback: row.ChannelFallback}
	}

	mu.Lock()
	byUser = built
	loadedAt = time.Now()
	mu.Unlock()
	return nil
}

func loaded() map[int]map[string]Discounts {
	mu.RLock()
	defer mu.RUnlock()
	return byUser
}

func stale() bool {
	mu.RLock()
	defer mu.RUnlock()
	return time.Since(loadedAt) > cacheTTL
}

// ensureFresh 在缓存过期时刷新；并发请求只会有一次真正落库。
func ensureFresh() {
	if !stale() {
		return
	}
	reloadMu.Lock()
	defer reloadMu.Unlock()
	if !stale() {
		return
	}
	_ = Reload()
}

// GetDiscounts 返回客户在指定模型上的专属倍率。
// 精确匹配优先，其次使用该客户的 "*" 通配配置，都没有则返回原价。
func GetDiscounts(userId int, modelName string) Discounts {
	if userId <= 0 {
		return NeutralDiscounts()
	}
	ensureFresh()
	snapshot := loaded()

	models, ok := snapshot[userId]
	if !ok {
		return NeutralDiscounts()
	}
	if d, ok := models[modelName]; ok {
		return d
	}
	if d, ok := models[model.DiscountItemWildcard]; ok {
		return d
	}
	return NeutralDiscounts()
}

// SetUserDiscounts 覆盖写入某客户的倍率配置并立即刷新缓存。
func SetUserDiscounts(userId int, rows []model.UserModelDiscount) error {
	if err := model.ReplaceUserModelDiscounts(userId, rows); err != nil {
		return err
	}
	return Reload()
}

// ListUserDiscounts 返回某客户的原始倍率配置（含未生效项，供管理端编辑）。
func ListUserDiscounts(userId int) ([]model.UserModelDiscount, error) {
	return model.ListUserModelDiscounts(userId)
}
