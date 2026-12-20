package model

import (
	"strings"

	"gorm.io/gorm"
)

// UserModelDiscountFilter 是「客户折扣总览」的筛选条件。
// ChannelId 传 0 表示不限渠道；OnlyWithChannel 只保留指定了渠道的行。
type UserModelDiscountFilter struct {
	Keyword         string
	Model           string
	ChannelId       int
	OnlyWithChannel bool
	Page            int
	PageSize        int
}

// UserModelDiscountOverviewRow 是总览列表的一行：折扣配置 + 客户信息 + 指定渠道信息。
// ChannelStatus 为 nil 表示该行没有指定渠道或渠道已不存在。
type UserModelDiscountOverviewRow struct {
	UserId          int     `json:"user_id"`
	Username        string  `json:"username"`
	DisplayName     string  `json:"display_name"`
	ModelName       string  `json:"model_name"`
	DiscountRatio   float64 `json:"discount_ratio"`
	ChannelId       int     `json:"channel_id"`
	ChannelFallback bool    `json:"channel_fallback"`
	ChannelName     string  `json:"channel_name"`
	ChannelStatus   *int    `json:"channel_status"`
	Remark          string  `json:"remark"`
	Enabled         bool    `json:"enabled"`
	UpdatedAt       int64   `json:"updated_at"`
}

const userModelDiscountOverviewSelect = `
user_model_discounts.user_id AS user_id,
COALESCE(users.username, '') AS username,
COALESCE(users.display_name, '') AS display_name,
user_model_discounts.model_name AS model_name,
user_model_discounts.discount_ratio AS discount_ratio,
user_model_discounts.channel_id AS channel_id,
user_model_discounts.channel_fallback AS channel_fallback,
COALESCE(channels.name, '') AS channel_name,
channels.status AS channel_status,
COALESCE(user_model_discounts.remark, '') AS remark,
user_model_discounts.enabled AS enabled,
COALESCE(user_model_discounts.updated_at, 0) AS updated_at`

// applyUserModelDiscountFilters 把筛选条件挂到查询上，计数与取数共用，避免条件漂移。
func applyUserModelDiscountFilters(q *gorm.DB, filter UserModelDiscountFilter) *gorm.DB {
	q = q.Where("user_model_discounts.enabled = ?", true)
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where(
			"(users.username LIKE ? OR users.display_name LIKE ? OR CAST(user_model_discounts.user_id AS CHAR) LIKE ?)",
			like, like, like,
		)
	}
	if model := strings.TrimSpace(filter.Model); model != "" {
		q = q.Where("user_model_discounts.model_name = ?", model)
	}
	if filter.ChannelId > 0 {
		q = q.Where("user_model_discounts.channel_id = ?", filter.ChannelId)
	}
	if filter.OnlyWithChannel {
		q = q.Where("user_model_discounts.channel_id > 0")
	}
	return q
}

// ListUserModelDiscountOverview 返回客户折扣总览的分页数据。
func ListUserModelDiscountOverview(filter UserModelDiscountFilter) ([]UserModelDiscountOverviewRow, int64, error) {
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}

	base := func() *gorm.DB {
		return DB.Table("user_model_discounts").
			Joins("LEFT JOIN users ON users.id = user_model_discounts.user_id").
			Joins("LEFT JOIN channels ON channels.id = user_model_discounts.channel_id")
	}

	var total int64
	if err := applyUserModelDiscountFilters(base(), filter).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	rows := make([]UserModelDiscountOverviewRow, 0, pageSize)
	err := applyUserModelDiscountFilters(base(), filter).
		Select(userModelDiscountOverviewSelect).
		Order("user_model_discounts.updated_at DESC").
		Order("user_model_discounts.id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// ListUserModelDiscountOverviewByUser 返回某个客户的全部折扣配置（含停用项与指定渠道信息）。
func ListUserModelDiscountOverviewByUser(userId int) ([]UserModelDiscountOverviewRow, error) {
	rows := make([]UserModelDiscountOverviewRow, 0, 32)
	err := DB.Table("user_model_discounts").
		Joins("LEFT JOIN users ON users.id = user_model_discounts.user_id").
		Joins("LEFT JOIN channels ON channels.id = user_model_discounts.channel_id").
		Where("user_model_discounts.user_id = ?", userId).
		Select(userModelDiscountOverviewSelect).
		Order("user_model_discounts.model_name ASC").
		Scan(&rows).Error
	return rows, err
}
