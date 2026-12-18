package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSegmentColumnDetectionAndWrite(t *testing.T) {
	path := t.TempDir() + "/segment_probe.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	previous := DB
	DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		DB = previous
	})
	if err := db.Exec(`CREATE TABLE channel_margin_monthly (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month varchar(7), channel_id INTEGER, channel_name varchar(191),
		user_id INTEGER, username varchar(191), model_name varchar(128),
		discount_ratio REAL, group_ratio REAL, requests INTEGER,
		prompt_tokens INTEGER, completion_tokens INTEGER, revenue_quota INTEGER,
		list_quota REAL, computed_at INTEGER,
		segment_start INTEGER, segment_end INTEGER, price_window_start INTEGER
	)`).Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	cols, err := db.Migrator().ColumnTypes(marginSegmentTableName)
	if err != nil {
		t.Fatalf("取列失败: %v", err)
	}
	for _, col := range cols {
		t.Logf("列 %s 类型 %s", col.Name(), col.DatabaseTypeName())
	}
	info := segmentColumns()
	t.Logf("探测结果 kind=%v type=%q", info.kind, info.typ)
	if info.kind == segmentKindMissing {
		t.Fatalf("表里明明有 segment_start，探测却认为没有")
	}

	if err := ReplaceChannelMarginMonthlyRows("2026-11", []ChannelMarginMonthly{
		{Month: "2026-11", ChannelId: 1, UserId: 1, ModelName: "m1", DiscountRatio: 1, GroupRatio: 1, Requests: 1, RevenueQuota: 10, ListQuota: 10},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	var raw []map[string]any
	if err := db.Table(marginSegmentTableName).Find(&raw).Error; err != nil {
		t.Fatalf("回读失败: %v", err)
	}
	t.Logf("表内实际数据: %+v", raw)
	if got := GetChannelMarginMonthlySegments("2026-11"); len(got) != 1 {
		t.Fatalf("时间段应能读回 1 行，实际 %d", len(got))
	}
}
