package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 「搜索用户」改成多选后，月度报表必须按勾选名单过滤，且排除用户优先生效。
func TestGetMonthlyMarginReportUserFilter(t *testing.T) {
	path := t.TempDir() + "/margin_user_filter.db"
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
	if err := db.Exec("INSERT INTO channels (id, name) VALUES (1, '官方中转')").Error; err != nil {
		t.Fatalf("插入渠道失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE users (id bigint, username varchar(191))").Error; err != nil {
		t.Fatalf("建用户表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO users (id, username) VALUES (11, 'alice'), (12, 'bob'), (13, 'carol')").Error; err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}

	monthStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	logs := []model.Log{
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", UserId: 11, CreatedAt: monthStart.Unix() + 60, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 50, Quota: 1000},
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", UserId: 12, CreatedAt: monthStart.Unix() + 120, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 50, Quota: 500},
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", UserId: 13, CreatedAt: monthStart.Unix() + 180, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 50, Quota: 300},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CostMode: model.ChannelCostModePrice, InputPrice: 0.5, OutputPrice: 2}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}

	month := MonthKey(monthStart)
	if _, err := ComputeChannelMarginMonth(context.Background(), month, MonthlyMarginComputeOptions{
		ChunkHours: time.Hour,
		ChunkSleep: time.Millisecond,
	}); err != nil {
		t.Fatalf("跑批失败: %v", err)
	}

	// 不勾选任何用户：全部用户都算。
	all, err := GetMonthlyMarginReport(month, GrossMarginDimensionUser, 0, nil, nil)
	if err != nil {
		t.Fatalf("读取全量报表失败: %v", err)
	}
	if all.TotalRevenueQuota != 1800 {
		t.Fatalf("全量收入期望 1800，实际 %d", all.TotalRevenueQuota)
	}

	// 多选 11、13：只要这两个用户。
	selected, err := GetMonthlyMarginReport(month, GrossMarginDimensionUser, 0, []int{11, 13}, nil)
	if err != nil {
		t.Fatalf("读取多选报表失败: %v", err)
	}
	if selected.TotalRevenueQuota != 1300 {
		t.Fatalf("多选收入期望 1300，实际 %d", selected.TotalRevenueQuota)
	}
	for _, row := range selected.Items {
		if row.UserId != 11 && row.UserId != 13 {
			t.Fatalf("多选结果出现了未勾选用户 %d", row.UserId)
		}
	}

	// 勾选 11、13 同时排除 13：排除优先生效。
	excluded, err := GetMonthlyMarginReport(month, GrossMarginDimensionUser, 0, []int{11, 13}, []int{13})
	if err != nil {
		t.Fatalf("读取排除报表失败: %v", err)
	}
	if excluded.TotalRevenueQuota != 1000 {
		t.Fatalf("排除后收入期望 1000，实际 %d", excluded.TotalRevenueQuota)
	}
	for _, row := range excluded.Items {
		if row.UserId == 13 {
			t.Fatalf("排除用户 13 仍出现在结果里")
		}
	}
}
