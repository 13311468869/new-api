package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 月度跑批的结果必须和实时聚合完全一致：分时间片聚合后合并，不能因为切片丢行或重复计数。
func TestComputeChannelMarginMonthMatchesLiveReport(t *testing.T) {
	path := t.TempDir() + "/margin_monthly.db"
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
		&model.Log{},
		&model.ChannelModelCost{},
		&model.UserModelDiscount{},
		&model.ChannelMarginMonthly{},
		&model.ChannelMarginMonthlyMeta{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE channels (id bigint, name varchar(191))").Error; err != nil {
		t.Fatalf("建渠道表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO channels (id, name) VALUES (1, '官方中转'), (3, 'xmrc-kimi')").Error; err != nil {
		t.Fatalf("插入渠道失败: %v", err)
	}

	// 固定在一个月的月初，跨多个 6 小时切片，验证切片合并。
	monthStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	logs := []model.Log{
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CreatedAt: monthStart.Unix() + 60, Type: model.LogTypeConsume, PromptTokens: 80, CompletionTokens: 72, Quota: 103},
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CreatedAt: monthStart.Unix() + 6*3600 + 30, Type: model.LogTypeConsume, PromptTokens: 31, CompletionTokens: 16, Quota: 48},
		{ChannelId: 3, ModelName: "kimi-k3.1-pro", CreatedAt: monthStart.AddDate(0, 0, 20).Unix() + 10, Type: model.LogTypeConsume, PromptTokens: 1000, CompletionTokens: 500, Quota: 1000},
		// 跨月边界：11 月的日志不能算进 10 月。
		{ChannelId: 3, ModelName: "kimi-k3.1-pro", CreatedAt: monthStart.AddDate(0, 1, 0).Unix() + 10, Type: model.LogTypeConsume, PromptTokens: 1000, CompletionTokens: 500, Quota: 1000},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CostMode: model.ChannelCostModePrice, InputPrice: 0.5, OutputPrice: 2}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 3, ModelName: "kimi-k3.1-pro", CostMode: model.ChannelCostModePrice, InputPrice: 0.1, OutputPrice: 0.4}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}

	month := MonthKey(monthStart)
	summary, err := ComputeChannelMarginMonth(context.Background(), month, MonthlyMarginComputeOptions{
		ChunkHours: time.Hour,
		ChunkSleep: 1 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("跑批失败: %v", err)
	}
	if summary.Rows != 2 {
		t.Fatalf("期望 2 行月度明细（两条已配成本模型），实际 %d", summary.Rows)
	}

	meta, err := model.GetChannelMarginMonthlyMeta(month)
	if err != nil || meta == nil {
		t.Fatalf("读取 meta 失败: %v", err)
	}
	if meta.Status != model.ChannelMarginMonthlyStatusSucceeded {
		t.Fatalf("meta 状态期望 succeeded，实际 %s", meta.Status)
	}

	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannel, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取月度报表失败: %v", err)
	}
	if !report.Generated {
		t.Fatalf("月度报表应标记为已生成")
	}
	if report.Month != month {
		t.Fatalf("报表月份期望 %s，实际 %s", month, report.Month)
	}
	// 与实时口径函数对照：同样的日志，收入/成本/毛利必须一致。
	live, err := GetGrossMarginReport(
		monthStart.Unix(),
		monthStart.AddDate(0, 1, 0).Unix(),
		0,
	)
	if err != nil {
		t.Fatalf("实时报表失败: %v", err)
	}
	if report.TotalRevenueQuota != live.TotalRevenueQuota {
		t.Fatalf("收入不一致：月度 %d / 实时 %d", report.TotalRevenueQuota, live.TotalRevenueQuota)
	}
	if report.TotalCostQuota != live.TotalCostQuota {
		t.Fatalf("成本不一致：月度 %d / 实时 %d", report.TotalCostQuota, live.TotalCostQuota)
	}
	if report.TotalGrossQuota != live.TotalGrossQuota {
		t.Fatalf("毛利不一致：月度 %d / 实时 %d", report.TotalGrossQuota, live.TotalGrossQuota)
	}
	if report.TotalRevenueQuota != 1151 {
		t.Fatalf("10 月收入期望 1151（不含 11 月日志），实际 %d", report.TotalRevenueQuota)
	}
}

// 跑批窗口判断：1 日 05:00 之前不跑，之后到窗口结束前都算到期，已成功则不再跑。
func TestChannelMarginBatchDue(t *testing.T) {
	path := t.TempDir() + "/margin_due.db"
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
	if err := db.AutoMigrate(&model.ChannelMarginMonthlyMeta{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	if ChannelMarginBatchDue(time.Date(2026, 11, 1, 4, 30, 0, 0, time.Local)) {
		t.Fatalf("1 日 05:00 之前不应跑批")
	}
	if !ChannelMarginBatchDue(time.Date(2026, 11, 1, 5, 10, 0, 0, time.Local)) {
		t.Fatalf("1 日 05:10 应跑批")
	}
	if !ChannelMarginBatchDue(time.Date(2026, 11, 3, 23, 0, 0, 0, time.Local)) {
		t.Fatalf("窗口内补跑应允许")
	}
	if ChannelMarginBatchDue(time.Date(2026, 11, 6, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("超出窗口不应跑批")
	}

	if err := model.UpsertChannelMarginMonthlyMeta(&model.ChannelMarginMonthlyMeta{
		Month:       "2026-10",
		Status:      model.ChannelMarginMonthlyStatusSucceeded,
		GeneratedAt: 1,
	}); err != nil {
		t.Fatalf("写 meta 失败: %v", err)
	}
	if ChannelMarginBatchDue(time.Date(2026, 11, 2, 8, 0, 0, 0, time.Local)) {
		t.Fatalf("上个月已成功生成后不应重复跑批")
	}
}

// 同一渠道×模型月中改价：跑批必须按生效时间切成两段，并分别用对应进价算成本。
func TestComputeChannelMarginMonthSplitsByCostEffectiveTime(t *testing.T) {
	path := t.TempDir() + "/margin_monthly_price_change.db"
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
		&model.Log{},
		&model.ChannelModelCost{},
		&model.ChannelModelCostHistory{},
		&model.ChannelMarginMonthlyMeta{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 手工建带时间段三列的表，模拟线上已经存在的 BIGINT 形态。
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

	monthStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	if err := model.UpsertChannelModelCost(&model.ChannelModelCost{
		ChannelId: 9, ModelName: "wan3.0-video", CostMode: model.ChannelCostModePrice,
		InputPrice: 0.1, OutputPrice: 0.4,
		EffectiveTime: monthStart.AddDate(0, 0, 1).Unix(),
	}); err != nil {
		t.Fatalf("首次进价失败: %v", err)
	}
	if err := model.UpsertChannelModelCost(&model.ChannelModelCost{
		ChannelId: 9, ModelName: "wan3.0-video", CostMode: model.ChannelCostModePrice,
		InputPrice: 0.2, OutputPrice: 0.8,
		EffectiveTime: monthStart.AddDate(0, 0, 15).Unix(),
	}); err != nil {
		t.Fatalf("改价失败: %v", err)
	}

	logs := []model.Log{
		{ChannelId: 9, ModelName: "wan3.0-video", CreatedAt: monthStart.AddDate(0, 0, 2).Unix(), Type: model.LogTypeConsume, PromptTokens: 1000, CompletionTokens: 500, Quota: 100},
		{ChannelId: 9, ModelName: "wan3.0-video", CreatedAt: monthStart.AddDate(0, 0, 20).Unix(), Type: model.LogTypeConsume, PromptTokens: 1000, CompletionTokens: 500, Quota: 100},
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
	report, err := GetMonthlyMarginReport(month, GrossMarginDimensionChannel, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取报表失败: %v", err)
	}
	if len(report.Items) != 2 {
		t.Fatalf("月中改价应拆成 2 个时间段，实际 %d: %+v", len(report.Items), report.Items)
	}
	// 旧价 150 + 新价 300 = 450；如果整月都用新价是 600，用旧价是 300。
	if report.TotalCostQuota != 450 {
		t.Fatalf("跨生效时间成本期望 450，实际 %d", report.TotalCostQuota)
	}
}
