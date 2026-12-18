package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UpstreamResource 上游资源：一个上游账号/供应商可能对应多个渠道。
// 渠道通过 upstream_id 归属到某个上游资源，便于按上游维度统计成本与毛利。
type UpstreamResource struct {
	Id          int    `json:"id"`
	Name        string `json:"name" gorm:"type:varchar(128);not null;index"`
	Provider    string `json:"provider" gorm:"type:varchar(64);index"` // bailian / volcengine / ds / custom ...
	Account     string `json:"account" gorm:"type:varchar(128)"`       // 上游账号标识，如阿里云主账号 ID
	BaseURL     string `json:"base_url" gorm:"type:varchar(255)"`
	Contact     string `json:"contact" gorm:"type:varchar(128)"`
	Note        string `json:"note" gorm:"type:varchar(255)"`
	Status      int    `json:"status" gorm:"default:1"`
	CreatedTime int64  `json:"created_time" gorm:"bigint"`
	UpdatedTime int64  `json:"updated_time" gorm:"bigint"`

	// 统计字段，不落库。
	ChannelCount int64 `json:"channel_count" gorm:"-"`
}

var ErrUpstreamResourceNotFound = errors.New("upstream resource not found")
var ErrUpstreamResourceInUse = errors.New("upstream resource is still bound to channels")

func normalizeUpstreamProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

func (u *UpstreamResource) normalize() {
	u.Name = strings.TrimSpace(u.Name)
	u.Provider = normalizeUpstreamProvider(u.Provider)
	u.Account = strings.TrimSpace(u.Account)
	u.BaseURL = strings.TrimSpace(u.BaseURL)
	u.Contact = strings.TrimSpace(u.Contact)
	u.Note = strings.TrimSpace(u.Note)
}

func ListUpstreamResources() ([]*UpstreamResource, error) {
	var rows []*UpstreamResource
	if err := DB.Order("id desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rows, nil
	}
	// 一次性统计每个上游下的渠道数量。
	type countRow struct {
		UpstreamId int
		Count      int64
	}
	var counts []countRow
	if err := DB.Model(&Channel{}).
		Select("upstream_id as upstream_id, count(*) as count").
		Where("upstream_id IS NOT NULL").
		Group("upstream_id").
		Scan(&counts).Error; err != nil {
		return nil, err
	}
	byUpstream := make(map[int]int64, len(counts))
	for _, row := range counts {
		byUpstream[row.UpstreamId] = row.Count
	}
	for _, row := range rows {
		row.ChannelCount = byUpstream[row.Id]
	}
	return rows, nil
}

func GetUpstreamResourceById(id int) (*UpstreamResource, error) {
	if id <= 0 {
		return nil, ErrUpstreamResourceNotFound
	}
	var row UpstreamResource
	if err := DB.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpstreamResourceNotFound
		}
		return nil, err
	}
	var count int64
	if err := DB.Model(&Channel{}).Where("upstream_id = ?", id).Count(&count).Error; err != nil {
		return nil, err
	}
	row.ChannelCount = count
	return &row, nil
}

func InsertUpstreamResource(row *UpstreamResource) error {
	if row == nil {
		return ErrUpstreamResourceNotFound
	}
	row.normalize()
	if row.Name == "" {
		return errors.New("upstream name cannot be empty")
	}
	if row.Status == 0 {
		row.Status = 1
	}
	now := common.GetTimestamp()
	row.CreatedTime = now
	row.UpdatedTime = now
	return DB.Create(row).Error
}

func UpdateUpstreamResource(row *UpstreamResource) error {
	if row == nil || row.Id <= 0 {
		return ErrUpstreamResourceNotFound
	}
	existing, err := GetUpstreamResourceById(row.Id)
	if err != nil {
		return err
	}
	row.normalize()
	if row.Name == "" {
		return errors.New("upstream name cannot be empty")
	}
	row.CreatedTime = existing.CreatedTime
	row.UpdatedTime = common.GetTimestamp()
	if row.Status == 0 {
		row.Status = existing.Status
	}
	return DB.Model(&UpstreamResource{}).Where("id = ?", row.Id).Updates(map[string]any{
		"name":         row.Name,
		"provider":     row.Provider,
		"account":      row.Account,
		"base_url":     row.BaseURL,
		"contact":      row.Contact,
		"note":         row.Note,
		"status":       row.Status,
		"updated_time": row.UpdatedTime,
	}).Error
}

// DeleteUpstreamResource 只在没有渠道绑定时允许删除，避免渠道悬空。
func DeleteUpstreamResource(id int) error {
	if id <= 0 {
		return ErrUpstreamResourceNotFound
	}
	if _, err := GetUpstreamResourceById(id); err != nil {
		return err
	}
	var bound int64
	if err := DB.Model(&Channel{}).Where("upstream_id = ?", id).Count(&bound).Error; err != nil {
		return err
	}
	if bound > 0 {
		return ErrUpstreamResourceInUse
	}
	return DB.Delete(&UpstreamResource{}, "id = ?", id).Error
}

// SetChannelUpstream 显式写 upstream_id，支持置空（传 nil），
// 不走 Channel.Update 的零值跳过逻辑。
func SetChannelUpstream(channelID int, upstreamID *int) error {
	if channelID <= 0 {
		return errors.New("invalid channel id")
	}
	if upstreamID != nil && *upstreamID > 0 {
		if _, err := GetUpstreamResourceById(*upstreamID); err != nil {
			return err
		}
	}
	if upstreamID != nil && *upstreamID <= 0 {
		upstreamID = nil
	}
	return DB.Model(&Channel{}).Where("id = ?", channelID).
		Update("upstream_id", upstreamID).Error
}
