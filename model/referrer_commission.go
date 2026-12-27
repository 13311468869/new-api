package model

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// 推荐人提成的默认口径：毛利 × 25% × (1 - 6.9%)。
// 旧版本把这两个值写死在 service/affiliate.go；现在改为按推荐人配置，
// 只有没有配置的推荐人才回退到这两个默认值，保证存量金额不变。
const (
	DefaultReferrerCommissionRate    = 0.25
	DefaultReferrerCommissionTaxRate = 0.069
)

// ReferrerCommissionConfig 是单个推荐人的税费点数与提成比例配置。
// 只影响「我的客户」里的提成展示，不参与用户余额、令牌额度或转发计费。
type ReferrerCommissionConfig struct {
	Id             int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ReferrerId     int     `json:"referrer_id" gorm:"not null;uniqueIndex:idx_referrer_commission"`
	TaxRate        float64 `json:"tax_rate" gorm:"type:double;not null;default:0.069"`
	CommissionRate float64 `json:"commission_rate" gorm:"type:double;not null;default:0.25"`
	Remark         string  `json:"remark" gorm:"type:varchar(255)"`
	CreatedAt      int64   `json:"created_at" gorm:"bigint"`
	UpdatedAt      int64   `json:"updated_at" gorm:"bigint"`
}

func (ReferrerCommissionConfig) TableName() string {
	return "referrer_commission_configs"
}

// ReferrerCommissionSummary 是推荐人管理列表的一行。
// 没有配置的推荐人也会出现在列表里，此时 Configured=false，费率和提成取默认值。
type ReferrerCommissionSummary struct {
	ReferrerId     int     `json:"referrer_id"`
	Username       string  `json:"username"`
	DisplayName    string  `json:"display_name"`
	Remark         string  `json:"remark"`
	CustomerCount  int64   `json:"customer_count"`
	TaxRate        float64 `json:"tax_rate"`
	CommissionRate float64 `json:"commission_rate"`
	Configured     bool    `json:"configured"`
	UpdatedAt      int64   `json:"updated_at"`
}

func GetReferrerCommissionConfig(referrerId int) (*ReferrerCommissionConfig, error) {
	if referrerId <= 0 {
		return nil, nil
	}
	var row ReferrerCommissionConfig
	err := DB.Where("referrer_id = ?", referrerId).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func UpsertReferrerCommissionConfig(row *ReferrerCommissionConfig) error {
	if row == nil || row.ReferrerId <= 0 {
		return errors.New("invalid referrer")
	}
	now := common.GetTimestamp()
	var existing ReferrerCommissionConfig
	err := DB.Where("referrer_id = ?", row.ReferrerId).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row.Id = 0
		row.CreatedAt = now
		row.UpdatedAt = now
		return DB.Create(row).Error
	}
	if err != nil {
		return err
	}
	return DB.Model(&ReferrerCommissionConfig{}).
		Where("id = ?", existing.Id).
		Updates(map[string]any{
			"tax_rate":        row.TaxRate,
			"commission_rate": row.CommissionRate,
			"remark":          row.Remark,
			"updated_at":      now,
		}).Error
}

func applyReferrerKeyword(query *gorm.DB, keyword string) *gorm.DB {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return query
	}
	like := "%" + keyword + "%"
	if id, err := strconv.Atoi(keyword); err == nil {
		return query.Where(
			"(u.id = ? OR u.username LIKE ? OR u.display_name LIKE ? OR u.remark LIKE ?)",
			id, like, like, like,
		)
	}
	return query.Where(
		"(u.username LIKE ? OR u.display_name LIKE ? OR u.remark LIKE ?)",
		like, like, like,
	)
}

// ListReferrerCommissionSummaries 返回有被推荐客户的用户，按用户 ID 倒序分页。
// 配置表只保存异常口径；没有配置行的推荐人按默认 25% / 6.9% 展示。
func ListReferrerCommissionSummaries(keyword string, offset, limit int) ([]ReferrerCommissionSummary, int64, error) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	countQuery := DB.Table("users AS u").
		Joins("JOIN users AS c ON c.inviter_id = u.id AND c.deleted_at IS NULL").
		Where("u.deleted_at IS NULL")
	countQuery = applyReferrerKeyword(countQuery, keyword)
	var total int64
	if err := countQuery.Distinct("u.id").Count(&total).Error; err != nil {
		return nil, 0, err
	}

	listQuery := DB.Table("users AS u").
		Joins("JOIN users AS c ON c.inviter_id = u.id AND c.deleted_at IS NULL").
		Joins("LEFT JOIN referrer_commission_configs AS cfg ON cfg.referrer_id = u.id").
		Where("u.deleted_at IS NULL")
	listQuery = applyReferrerKeyword(listQuery, keyword)

	var rows []ReferrerCommissionSummary
	err := listQuery.
		Select(`u.id AS referrer_id,
			u.username,
			COALESCE(u.display_name, '') AS display_name,
			COALESCE(cfg.remark, '') AS remark,
			COUNT(c.id) AS customer_count,
			COALESCE(cfg.tax_rate, 0.069) AS tax_rate,
			COALESCE(cfg.commission_rate, 0.25) AS commission_rate,
			CASE WHEN cfg.id IS NULL THEN 0 ELSE 1 END AS configured,
			COALESCE(cfg.updated_at, 0) AS updated_at`).
		Group("u.id, u.username, u.display_name, cfg.id, cfg.remark, cfg.tax_rate, cfg.commission_rate, cfg.updated_at").
		Order("u.id DESC").
		Offset(offset).
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
