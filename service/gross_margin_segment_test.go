package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 时间段与排除用户的行为：这是 ai 版渠道毛利页的两个核心差异，必须逐项验证。
func TestMonthlyMarginSegmentsAndExclude(t *testing.T) {
	path := t.TempDir() + "/margin_segment.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	previous := model.DB
	previousLog := model.LOG_DB
	model.DB = db
	model.LOG_DB = nil
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
		model.LOG_DB = previousLog
	})

	if err := db.AutoMigrate(
		&model.ChannelModelCost{},
		&model.ChannelModelCostHistory{},
		&model.ChannelMarginMonthlyMeta{},
		&model.UserModelDiscount{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 手工建带时间段三列的表：模拟 ai 版跑批落下的表结构（BIGINT 形态）。
	if err := db.Exec(`CREATE TABLE channel_margin_monthly (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month varchar(7), channel_id INTEGER, channel_name varchar(191),
		user_id INTEGER, username varchar(191), model_name varchar(128),
		discount_ratio REAL, group_ratio REAL, requests INTEGER,
		prompt_tokens INTEGER, completion_tokens INTEGER, revenue_quota INTEGER,
		list_quota REAL, computed_at INTEGER,
		segment_start INTEGER, segment_end INTEGER, price_window_start INTEGER
	)`).Error; err != nil {
		t.Fatalf("建月度表失败: %v", err)
	}

	month := "2026-11"
	monthStart := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	rows := []model.ChannelMarginMonthly{
		{Month: month, ChannelId: 1, UserId: 1, ModelName: "m1", DiscountRatio: 1, GroupRatio: 1, Requests: 2, RevenueQuota: 100, ListQuota: 100},
		{Month: month, ChannelId: 1, UserId: 2, ModelName: "m1", DiscountRatio: 1, GroupRatio: 1, Requests: 1, RevenueQuota: 50, ListQuota: 50},
	}
	if err := model.ReplaceChannelMarginMonthlyRows(month, rows); err != nil {
		t.Fatalf("写入月度明细失败: %v", err)
	}

	// 跑批必须把时间段写进去，否则重算一次就把 ai 版留下的时间段抹空。
	segments := model.GetChannelMarginMonthlySegments(month)
	if len(segments) != len(rows) {
		t.Fatalf("时间段行数期望 %d，实际 %d", len(rows), len(segments))
	}
	wantStart := strconv.FormatInt(monthStart.Unix(), 10)
	for _, seg := range segments {
		if seg.SegmentStart != wantStart {
			t.Fatalf("segment_start 期望 %s，实际 %q", wantStart, seg.SegmentStart)
		}
	}

	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取报表失败: %v", err)
	}
	if len(report.Items) != 2 {
		t.Fatalf("明细行数期望 2，实际 %d", len(report.Items))
	}
	if report.TotalRevenueQuota != 150 {
		t.Fatalf("实收合计期望 150，实际 %d", report.TotalRevenueQuota)
	}
	for _, item := range report.Items {
		if item.SegmentStart == "" || item.SegmentEnd == "" {
			t.Fatalf("报表行缺少时间段：%+v", item)
		}
	}

	// 排除用户 2：行消失，汇总同步变小（不能只是隐藏行还留着金额）。
	excluded, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, []int{2})
	if err != nil {
		t.Fatalf("排除用户后读取失败: %v", err)
	}
	if len(excluded.Items) != 1 {
		t.Fatalf("排除后行数期望 1，实际 %d", len(excluded.Items))
	}
	if excluded.TotalRevenueQuota != 100 {
		t.Fatalf("排除后实收期望 100，实际 %d", excluded.TotalRevenueQuota)
	}

	// 同一渠道同用户同模型但时间段不同 → 必须拆成两行，不能被折叠成一行。
	if err := db.Exec(`UPDATE channel_margin_monthly SET user_id = 1, segment_start = ?, segment_end = ?
		WHERE user_id = 2`, monthStart.AddDate(0, 0, 15).Unix(), monthStart.AddDate(0, 0, 16).Unix()).Error; err != nil {
		t.Fatalf("改造时间段失败: %v", err)
	}
	split, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("按时间段读取失败: %v", err)
	}
	if len(split.Items) != 2 {
		t.Fatalf("不同时间段应拆成 2 行，实际 %d", len(split.Items))
	}
	if split.Items[0].SegmentStart == split.Items[1].SegmentStart && split.Items[0].ModelName == split.Items[1].ModelName {
		t.Fatalf("两行时间段相同，说明分组键没带时间: %+v", split.Items)
	}
}

// 进价历史：覆盖配置前先把旧值留档，并且能按渠道+模型查回来、按 id 删掉。
func TestChannelModelCostHistory(t *testing.T) {
	path := t.TempDir() + "/cost_history.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	previous := model.DB
	model.DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
	})
	if err := db.AutoMigrate(&model.ChannelModelCost{}, &model.ChannelModelCostHistory{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	if err := model.UpsertChannelModelCost(&model.ChannelModelCost{
		ChannelId: 7, ModelName: "m1", CostMode: model.ChannelCostModeRatio, CostRatio: 0.6,
		EffectiveTime: base,
	}); err != nil {
		t.Fatalf("首次保存失败: %v", err)
	}
	if err := model.UpsertChannelModelCost(&model.ChannelModelCost{
		ChannelId: 7, ModelName: "m1", CostMode: model.ChannelCostModeRatio, CostRatio: 0.5,
		EffectiveTime: base + 3600,
	}); err != nil {
		t.Fatalf("再次保存失败: %v", err)
	}

	items, err := model.ListChannelModelCostHistories(7, "m1")
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("历史条数期望 1（首次保存没有旧值可留档），实际 %d", len(items))
	}
	if items[0].CostRatio != 0.6 {
		t.Fatalf("历史应记录被覆盖前的 0.6，实际 %v", items[0].CostRatio)
	}
	if items[0].EffectiveTime != base {
		t.Fatalf("历史应记录旧版本生效时间 %d，实际 %d", base, items[0].EffectiveTime)
	}
	latest, ok := model.GetChannelModelCostFor(7, "m1")
	if !ok {
		t.Fatalf("读取当前进价失败")
	}
	if latest.EffectiveTime != base+3600 || latest.CostRatio != 0.5 {
		t.Fatalf("当前进价应是最新生效时间+新进价，实际 %+v", latest)
	}
	if err := model.DeleteChannelModelCostHistory(items[0].Id); err != nil {
		t.Fatalf("删除历史失败: %v", err)
	}
	after, err := model.ListChannelModelCostHistories(7, "m1")
	if err != nil {
		t.Fatalf("删除后读取失败: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("删除后应没有历史，实际 %d", len(after))
	}
}

// 同一渠道×模型有多个生效时间时，历史版本必须按区间取，而不是永远用当前价格。
func TestChannelCostVersionIndexByEffectiveTime(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	idx := newChannelCostVersionIndex(
		[]model.ChannelModelCost{{
			Id: 2, ChannelId: 7, ModelName: "m1", CostMode: model.ChannelCostModeRatio,
			CostRatio: 0.45, EffectiveTime: base + 3600,
		}},
		[]model.ChannelModelCostHistory{{
			Id: 1, ChannelId: 7, ModelName: "m1", CostMode: model.ChannelCostModeRatio,
			CostRatio: 0.6, EffectiveTime: base,
		}},
	)
	before, ok := idx.at(7, "m1", base+1800)
	if !ok || before.CostRatio != 0.6 {
		t.Fatalf("生效前应取历史 0.6，实际 %+v ok=%v", before, ok)
	}
	after, ok := idx.at(7, "m1", base+3601)
	if !ok || after.CostRatio != 0.45 {
		t.Fatalf("生效后应取当前 0.45，实际 %+v ok=%v", after, ok)
	}

	// effective_time=0 是升级前存量：按一直生效处理，不启用历史，保护老报表。
	legacy := newChannelCostVersionIndex(
		[]model.ChannelModelCost{{Id: 3, ChannelId: 7, ModelName: "m1", CostRatio: 0.5}},
		[]model.ChannelModelCostHistory{{Id: 1, ChannelId: 7, ModelName: "m1", CostRatio: 0.6, EffectiveTime: base}},
	)
	old, ok := legacy.at(7, "m1", base-1)
	if !ok || old.CostRatio != 0.5 {
		t.Fatalf("存量配置应一直取当前 0.5，实际 %+v ok=%v", old, ok)
	}

	windows := costWindows(base-3600, base+7200, idx)
	if len(windows) != 3 {
		t.Fatalf("两个生效时间点应把区间切成 3 段，实际 %+v", windows)
	}
	if windows[2].Start != base+3600 {
		t.Fatalf("最后一段应从新生效时间开始，实际 %+v", windows)
	}
}
