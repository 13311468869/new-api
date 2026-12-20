package model

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestClampDiscountRatio(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{-0.5, 0},
		{0, 0},
		{0.56, 0.56},
		{1, 1},
		{1.2, 1},
		{2, 1},
	}
	for _, c := range cases {
		if got := clampDiscountRatio(c.in); got != c.want {
			t.Fatalf("clampDiscountRatio(%v)=%v, want %v", c.in, got, c.want)
		}
	}
}

func TestNormalizeUserModelDiscount(t *testing.T) {
	// 空模型名
	if _, err := normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "   "}); err == nil {
		t.Fatal("expected error for empty model name")
	}

	// 通配 "*" 允许
	row, err := normalizeUserModelDiscount(3, UserModelDiscount{
		ModelName:     " * ",
		DiscountRatio: 0.8,
		Remark:        "  代理价  ",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if row.UserId != 3 || row.ModelName != "*" {
		t.Fatalf("unexpected user/model: %d %q", row.UserId, row.ModelName)
	}
	if row.DiscountRatio != 0.8 {
		t.Fatalf("ratio=%v, want 0.8", row.DiscountRatio)
	}
	if row.Remark != "代理价" {
		t.Fatalf("remark=%q, want trimmed", row.Remark)
	}

	// 备注超长按字符截断到 255
	long := strings.Repeat("折", 300)
	row, err = normalizeUserModelDiscount(3, UserModelDiscount{
		ModelName: "deepseek-v4-1-flash",
		Remark:    long,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len([]rune(row.Remark)) != 255 {
		t.Fatalf("remark rune len=%d, want 255", len([]rune(row.Remark)))
	}

	// 加价被压回 1，负数按免费
	row, _ = normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "m", DiscountRatio: 1.5})
	if row.DiscountRatio != 1 {
		t.Fatalf("ratio=%v, want 1", row.DiscountRatio)
	}
	row, _ = normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "m", DiscountRatio: -1})
	if row.DiscountRatio != 0 {
		t.Fatalf("ratio=%v, want 0", row.DiscountRatio)
	}
}

// legacyUserModelDiscount 是加 channel_fallback 列之前的表结构，用来验证线上
// 老库升级时 AutoMigrate 会补列且老数据默认「锁定」。
type legacyUserModelDiscount struct {
	Id            int     `gorm:"primaryKey;autoIncrement"`
	UserId        int     `gorm:"not null;uniqueIndex:idx_user_model_discount"`
	ModelName     string  `gorm:"type:varchar(255);not null;uniqueIndex:idx_user_model_discount"`
	DiscountRatio float64 `gorm:"type:double;not null;default:1"`
	ChannelId     int     `gorm:"not null;default:0"`
	Remark        string  `gorm:"type:varchar(255)"`
	Enabled       bool    `gorm:"not null;default:true"`
	CreatedAt     int64   `gorm:"bigint"`
	UpdatedAt     int64   `gorm:"bigint"`
}

func (legacyUserModelDiscount) TableName() string { return "user_model_discounts" }

func TestAutoMigrateAddsChannelFallback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	if err := db.AutoMigrate(&legacyUserModelDiscount{}); err != nil {
		t.Fatalf("migrate legacy table: %v", err)
	}
	legacy := &legacyUserModelDiscount{UserId: 1, ModelName: "m-legacy", DiscountRatio: 0.9, ChannelId: 5, Enabled: true}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	if err := db.AutoMigrate(&UserModelDiscount{}); err != nil {
		t.Fatalf("migrate new schema: %v", err)
	}

	var rows []UserModelDiscount
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("read rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows=%d, want 1", len(rows))
	}
	if rows[0].ChannelFallback {
		t.Fatalf("老数据升级后应默认锁定（channel_fallback=false）")
	}
	if rows[0].ChannelId != 5 || rows[0].DiscountRatio != 0.9 {
		t.Fatalf("老数据字段被改动: channel=%d ratio=%v", rows[0].ChannelId, rows[0].DiscountRatio)
	}

	if err := db.Model(&UserModelDiscount{}).Where("id = ?", rows[0].Id).
		Update("channel_fallback", true).Error; err != nil {
		t.Fatalf("toggle fallback: %v", err)
	}
	var reloaded UserModelDiscount
	if err := db.First(&reloaded, rows[0].Id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if !reloaded.ChannelFallback {
		t.Fatalf("channel_fallback 写入后应可读回")
	}
}
