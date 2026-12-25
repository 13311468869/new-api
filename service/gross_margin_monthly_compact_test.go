package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// newCompactMarginDB 建一个带时间段三列的月度表，模拟线上 ai 版结构。
func newCompactMarginDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/compact_margin.db"), &gorm.Config{})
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
		&model.Log{},
		&model.ChannelModelCost{},
		&model.ChannelModelCostHistory{},
		&model.UserModelDiscount{},
		&model.ChannelMarginMonthlyMeta{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Exec(`CREATE TABLE channels (id bigint, name varchar(191))`).Error; err != nil {
		t.Fatalf("建渠道表失败: %v", err)
	}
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
	return db
}

// 别的渠道改价不能在当前渠道的月度明细里切出一条新记录；跑批切片仍按 6 小时小片。
func TestMonthlyMarginCompactIgnoresOtherChannelCostChange(t *testing.T) {
	db := newCompactMarginDB(t)
	monthStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)

	if err := db.Create(&model.ChannelModelCost{
		ChannelId: 1, ModelName: "m1", CostMode: model.ChannelCostModePrice,
		InputPrice: 0.1, OutputPrice: 0.4, EffectiveTime: monthStart.Unix(),
	}).Error; err != nil {
		t.Fatalf("写渠道 1 进价失败: %v", err)
	}
	// 渠道 2 的改价会生成一个全局价格窗口，但不应该影响渠道 1。
	if err := db.Create(&model.ChannelModelCost{
		ChannelId: 2, ModelName: "m2", CostMode: model.ChannelCostModePrice,
		InputPrice: 0.2, OutputPrice: 0.8,
		EffectiveTime: monthStart.AddDate(0, 0, 10).Unix(),
	}).Error; err != nil {
		t.Fatalf("写渠道 2 进价失败: %v", err)
	}

	logs := []model.Log{
		{ChannelId: 1, ModelName: "m1", UserId: 5, CreatedAt: monthStart.AddDate(0, 0, 1).Unix(), Type: model.LogTypeConsume, Quota: 100},
		{ChannelId: 1, ModelName: "m1", UserId: 5, CreatedAt: monthStart.AddDate(0, 0, 20).Unix(), Type: model.LogTypeConsume, Quota: 100},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}

	month := MonthKey(monthStart)
	summary, err := ComputeChannelMarginMonth(context.Background(), month, MonthlyMarginComputeOptions{
		ChunkHours: time.Hour,
		ChunkSleep: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("跑批失败: %v", err)
	}
	if summary.Rows != 1 {
		t.Fatalf("同价不应被别渠道改价拆行，期望 1 行，实际 %d", summary.Rows)
	}

	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取报表失败: %v", err)
	}
	if len(report.Items) != 1 || report.Items[0].Requests != 2 {
		t.Fatalf("期望 1 行、2 个请求，实际 %+v", report.Items)
	}
}

// 月度表里的出价折扣是历史事实：旧流水的 1.00 不能被今天配置的 0.4 回填。
func TestMonthlyMarginBidDiscountHistoryNotBackfilled(t *testing.T) {
	db := newCompactMarginDB(t)
	monthStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)

	if err := db.Create(&model.ChannelModelCost{
		ChannelId: 1, ModelName: "m1", CostMode: model.ChannelCostModeRatio,
		CostRatio: 0.5, EffectiveTime: monthStart.Unix(),
	}).Error; err != nil {
		t.Fatalf("写进价失败: %v", err)
	}
	if err := db.Create(&model.UserModelDiscount{
		UserId: 5, ModelName: "m1", DiscountRatio: 0.4, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("写客户折扣失败: %v", err)
	}

	logs := []model.Log{
		{ChannelId: 1, ModelName: "m1", UserId: 5, CreatedAt: monthStart.AddDate(0, 0, 1).Unix(), Type: model.LogTypeConsume, Quota: 100,
			Other: `{"user_discounts":{"ratio":1}}`},
		{ChannelId: 1, ModelName: "m1", UserId: 5, CreatedAt: monthStart.AddDate(0, 0, 20).Unix(), Type: model.LogTypeConsume, Quota: 40,
			Other: `{"user_discounts":{"ratio":0.4}}`},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}

	month := MonthKey(monthStart)
	if _, err := ComputeChannelMarginMonth(context.Background(), month, MonthlyMarginComputeOptions{
		ChunkHours: time.Hour,
		ChunkSleep: time.Millisecond,
	}); err != nil {
		t.Fatalf("跑批失败: %v", err)
	}
	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取报表失败: %v", err)
	}
	if len(report.Items) != 2 {
		t.Fatalf("出价变化应拆 2 行，实际 %d: %+v", len(report.Items), report.Items)
	}
	bids := map[int64]float64{}
	for _, item := range report.Items {
		bids[item.RevenueQuota] = item.BidDiscountRatio
	}
	if bids[100] != 1 {
		t.Fatalf("旧流水出价应为 1，实际 %v（不能回填当前 0.4）", bids[100])
	}
	if bids[40] != 0.4 {
		t.Fatalf("新流水出价应为 0.4，实际 %v", bids[40])
	}
}

// 141 的真实场景：别的渠道在 12-07/12-09/12-11/12-12/12-14/12-21 改价，
// 141 自己只有 0.34（旧）和 0.9（12-21 后）两档；出价从 1 变成 0.4。
// 应该只落 2 条记录，而不是被切 7 条。
func TestMonthlyMarginCompactActualChannel141Scenario(t *testing.T) {
	db := newCompactMarginDB(t)
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)

	// 141 当前行故意保留线上这种倒挂数据：当前 0.34 生效 11-01，历史里还有 0.3/0.9。
	if err := db.Create(&model.ChannelModelCost{
		ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
		CostRatio: 0.34, EffectiveTime: monthStart.AddDate(0, -1, 0).Unix(),
	}).Error; err != nil {
		t.Fatalf("写 141 当前进价失败: %v", err)
	}
	histories := []model.ChannelModelCostHistory{
		{ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio, CostRatio: 0.3,
			EffectiveTime: time.Date(2026, 12, 18, 20, 57, 0, 0, time.Local).Unix()},
		{ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio, CostRatio: 0.9,
			EffectiveTime: time.Date(2026, 12, 21, 10, 41, 0, 0, time.Local).Unix()},
	}
	if err := db.Create(&histories).Error; err != nil {
		t.Fatalf("写 141 历史进价失败: %v", err)
	}
	// 制造几个和 141 无关的全局切点。
	for _, other := range []model.ChannelModelCost{
		{ChannelId: 132, ModelName: "qwen3.8-max", CostMode: model.ChannelCostModeRatio, CostRatio: 0.4,
			EffectiveTime: time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local).Unix()},
		{ChannelId: 181, ModelName: "glm-5.3-flash-l-svip", CostMode: model.ChannelCostModeRatio, CostRatio: 0.38,
			EffectiveTime: time.Date(2026, 12, 21, 15, 40, 0, 0, time.Local).Unix()},
	} {
		if err := db.Create(&other).Error; err != nil {
			t.Fatalf("写其他渠道进价失败: %v", err)
		}
	}

	logs := []model.Log{
		{ChannelId: 141, ModelName: "glm-5.2", UserId: 5, CreatedAt: time.Date(2026, 12, 1, 0, 0, 7, 0, time.Local).Unix(),
			Type: model.LogTypeConsume, Quota: 100, Other: `{"user_discounts":{"ratio":1}}`},
		{ChannelId: 141, ModelName: "glm-5.2", UserId: 5, CreatedAt: time.Date(2026, 12, 17, 16, 57, 59, 0, time.Local).Unix(),
			Type: model.LogTypeConsume, Quota: 100, Other: `{"user_discounts":{"ratio":1}}`},
		{ChannelId: 141, ModelName: "glm-5.2", UserId: 5, CreatedAt: time.Date(2026, 12, 22, 5, 49, 24, 0, time.Local).Unix(),
			Type: model.LogTypeConsume, Quota: 40, Other: `{"user_discounts":{"ratio":0.4}}`},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}

	month := MonthKey(monthStart)
	summary, err := ComputeChannelMarginMonth(context.Background(), month, MonthlyMarginComputeOptions{
		ChunkHours: time.Hour,
		ChunkSleep: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("跑批失败: %v", err)
	}
	if summary.Rows != 2 {
		t.Fatalf("141 应按真实进价/出价变化落 2 行，实际 %d", summary.Rows)
	}

	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannelUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取报表失败: %v", err)
	}
	if len(report.Items) != 2 {
		t.Fatalf("期望 2 行，实际 %+v", report.Items)
	}
	if report.TotalRevenueQuota != 240 {
		t.Fatalf("实收合计期望 240，实际 %d", report.TotalRevenueQuota)
	}
	// 旧段 200 × 0.34 = 68，新段 100 × 0.9 = 90，合计 158。
	if report.TotalCostQuota != 158 {
		t.Fatalf("按历史 0.34/0.9 成本应为 158，实际 %d", report.TotalCostQuota)
	}
	oldBid, newBid := 0.0, 0.0
	for _, item := range report.Items {
		if item.RevenueQuota == 200 {
			oldBid = item.BidDiscountRatio
			if !strings.HasPrefix(item.SegmentStart, "2026-12-01") {
				t.Fatalf("旧段起点应为 12-01，实际 %+v", item)
			}
		}
		if item.RevenueQuota == 40 {
			newBid = item.BidDiscountRatio
			if !strings.HasPrefix(item.SegmentStart, "2026-12-22") {
				t.Fatalf("新段起点应为 12-22，实际 %+v", item)
			}
		}
	}
	if oldBid != 1 || newBid != 0.4 {
		t.Fatalf("出价历史错误：旧 %v 新 %v", oldBid, newBid)
	}
}

func TestChannelCostVersionIndexUsesLaterHistory(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	idx := newChannelCostVersionIndex(
		[]model.ChannelModelCost{{
			Id: 7, ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
			CostRatio: 0.34, EffectiveTime: base,
		}},
		[]model.ChannelModelCostHistory{
			{Id: 21, ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
				CostRatio: 0.3, EffectiveTime: base + 18*24*3600},
			{Id: 59, ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
				CostRatio: 0.9, EffectiveTime: base + 21*24*3600},
		},
	)
	before, ok := idx.at(141, "glm-5.2", base+3600)
	if !ok || before.CostRatio != 0.34 {
		t.Fatalf("12-01 应取 0.34，实际 %+v", before)
	}
	after, ok := idx.at(141, "glm-5.2", base+22*24*3600)
	if !ok || after.CostRatio != 0.9 {
		t.Fatalf("12-22 应取历史里的 0.9，实际 %+v", after)
	}
}

func TestUpsertChannelModelCostRejectsEffectiveBeforeHistory(t *testing.T) {
	db := newCompactMarginDB(t)
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	if err := db.Create(&model.ChannelModelCost{
		ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
		CostRatio: 0.34, EffectiveTime: base,
	}).Error; err != nil {
		t.Fatalf("写当前进价失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCostHistory{
		ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
		CostRatio: 0.9, EffectiveTime: base + 50*24*3600,
	}).Error; err != nil {
		t.Fatalf("写历史进价失败: %v", err)
	}
	err := model.UpsertChannelModelCost(&model.ChannelModelCost{
		ChannelId: 141, ModelName: "glm-5.2", CostMode: model.ChannelCostModeRatio,
		CostRatio: 0.34, EffectiveTime: base,
	})
	if err == nil || !strings.Contains(err.Error(), "历史版本") {
		t.Fatalf("早于历史版本的生效时间应拒绝，实际 err=%v", err)
	}
}
