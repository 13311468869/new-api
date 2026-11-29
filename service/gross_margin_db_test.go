package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 毛利报表必须端到端对得上：聚合消费日志 → 按渠道×模型配置算成本 → 收入减成本。
func TestGetGrossMarginReportAggregates(t *testing.T) {
	path := t.TempDir() + "/margin.db"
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
	if err := db.AutoMigrate(&model.Log{}, &model.ChannelModelCost{}, &model.UserModelDiscount{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE channels (id bigint, name varchar(191))").Error; err != nil {
		t.Fatalf("建渠道表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO channels (id, name) VALUES (1, '官方中转'), (3, 'xmrc-kimi')").Error; err != nil {
		t.Fatalf("插入渠道失败: %v", err)
	}

	now := time.Now().Unix()
	logs := []model.Log{
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CreatedAt: now - 60, Type: model.LogTypeConsume, PromptTokens: 80, CompletionTokens: 72, Quota: 103},
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CreatedAt: now - 30, Type: model.LogTypeConsume, PromptTokens: 31, CompletionTokens: 16, Quota: 48},
		{ChannelId: 3, ModelName: "kimi-k3.1-pro", CreatedAt: now - 10, Type: model.LogTypeConsume, PromptTokens: 1000, CompletionTokens: 500, Quota: 1000},
		// 未配置成本的模型：不能伪造毛利。
		{ChannelId: 1, ModelName: "unknown-model", CreatedAt: now - 5, Type: model.LogTypeConsume, PromptTokens: 10, CompletionTokens: 10, Quota: 100},
		// 非消费日志不参与报表。
		{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CreatedAt: now - 500, Type: model.LogTypeTopup, Quota: 9999},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}

	// 官方中转的 deepseek 按绝对单价结算：输入 $0.5/1M、输出 $2/1M。
	if err := db.Create(&model.ChannelModelCost{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CostMode: model.ChannelCostModePrice, InputPrice: 0.5, OutputPrice: 2}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}
	// xmrc-kimi 按另一个单价结算，证明同渠道内不同模型可以不同进价。
	if err := db.Create(&model.ChannelModelCost{ChannelId: 3, ModelName: "kimi-k3.1-pro", CostMode: model.ChannelCostModePrice, InputPrice: 0.1, OutputPrice: 0.4}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}

	report, err := GetGrossMarginReport(now-3600, now+10, 0)
	if err != nil {
		t.Fatalf("生成报表失败: %v", err)
	}
	if len(report.Items) != 3 {
		t.Fatalf("期望 3 行（两个已配成本模型 + 一个未配），实际 %d", len(report.Items))
	}

	row := func(channelId int, modelName string) *GrossMarginRow {
		t.Helper()
		for i := range report.Items {
			if report.Items[i].ChannelId == channelId && report.Items[i].ModelName == modelName {
				return &report.Items[i]
			}
		}
		t.Fatalf("报表缺少 %d/%s", channelId, modelName)
		return nil
	}

	deepseek := row(1, "deepseek-v4-1-flash")
	if deepseek.RevenueQuota != 151 {
		t.Fatalf("deepseek 收入期望 151，实际 %d", deepseek.RevenueQuota)
	}
	// (111*0.5 + 88*2) / 1e6 * 500000 = 115.75 → 116
	if deepseek.CostQuota != 116 {
		t.Fatalf("deepseek 成本期望 116，实际 %d", deepseek.CostQuota)
	}
	if deepseek.GrossQuota != 35 || !deepseek.HasCost {
		t.Fatalf("deepseek 毛利期望 35 且有成本，实际 %d has_cost=%v", deepseek.GrossQuota, deepseek.HasCost)
	}

	kimi := row(3, "kimi-k3.1-pro")
	if kimi.CostQuota != 150 {
		t.Fatalf("kimi 成本期望 150，实际 %d", kimi.CostQuota)
	}
	if kimi.GrossQuota != 850 {
		t.Fatalf("kimi 毛利期望 850，实际 %d", kimi.GrossQuota)
	}

	unknown := row(1, "unknown-model")
	if unknown.HasCost || unknown.GrossQuota != 0 {
		t.Fatalf("未配置成本的模型不应产生毛利，实际 has_cost=%v gross=%d", unknown.HasCost, unknown.GrossQuota)
	}
	if len(report.UncoveredModels) != 1 || report.UncoveredModels[0] != "unknown-model" {
		t.Fatalf("未覆盖模型清单不对: %v", report.UncoveredModels)
	}

	if report.TotalRevenueQuota != 1251 || report.CoveredRevenueQuota != 1151 {
		t.Fatalf("汇总收入期望 1251/已覆盖 1151，实际 %d/%d", report.TotalRevenueQuota, report.CoveredRevenueQuota)
	}
	if report.TotalCostQuota != 266 || report.TotalGrossQuota != 885 {
		t.Fatalf("汇总成本/毛利期望 266/885，实际 %d/%d", report.TotalCostQuota, report.TotalGrossQuota)
	}
	expectedRate := 885.0 / 1151.0
	if diff := report.TotalMarginRate - expectedRate; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("毛利率期望 %f，实际 %f", expectedRate, report.TotalMarginRate)
	}
}

// 缓存命中的请求 quota 会远低于 token 全价，成本必须随实收同步缩小，
// 否则会把赚钱的渠道算成亏损。这里用同一模型两个用户验证反推口径。
func TestGrossMarginRatioUsesRevenueAndDiscount(t *testing.T) {
	path := t.TempDir() + "/margin_ratio.db"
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
	if err := db.AutoMigrate(&model.Log{}, &model.ChannelModelCost{}, &model.UserModelDiscount{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE channels (id bigint, name varchar(191))").Error; err != nil {
		t.Fatalf("建渠道表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO channels (id, name) VALUES (2, 'xmrc')").Error; err != nil {
		t.Fatalf("插入渠道失败: %v", err)
	}

	now := time.Now().Unix()
	// user 1 无折扣：原价 400，因缓存命中实收只有 40。
	// user 3 五折：原价 400，实收 200。
	logs := []model.Log{
		{ChannelId: 2, ModelName: "m2", UserId: 1, CreatedAt: now - 30, Type: model.LogTypeConsume, PromptTokens: 4000, CompletionTokens: 100, Quota: 40},
		{ChannelId: 2, ModelName: "m2", UserId: 3, CreatedAt: now - 20, Type: model.LogTypeConsume, PromptTokens: 4000, CompletionTokens: 100, Quota: 200},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}
	if err := db.Create(&model.UserModelDiscount{UserId: 3, ModelName: "m2", DiscountRatio: 0.5, Enabled: true}).Error; err != nil {
		t.Fatalf("插入折扣失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 2, ModelName: "m2", CostMode: model.ChannelCostModeRatio, CostRatio: 0.45}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}

	report, err := GetGrossMarginReport(now-3600, now+10, 0)
	if err != nil {
		t.Fatalf("生成报表失败: %v", err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("期望 1 行，实际 %d", len(report.Items))
	}
	row := report.Items[0]
	if row.RevenueQuota != 240 {
		t.Fatalf("收入期望 240，实际 %d", row.RevenueQuota)
	}
	// user1: 40×0.45=18；user3: 200/0.5×0.45=180；合计 198。
	if row.CostQuota != 198 {
		t.Fatalf("成本期望 198，实际 %d", row.CostQuota)
	}
	if row.GrossQuota != 42 || !row.HasCost {
		t.Fatalf("毛利期望 42，实际 %d has_cost=%v", row.GrossQuota, row.HasCost)
	}
}
