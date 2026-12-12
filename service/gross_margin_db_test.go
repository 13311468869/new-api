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
	previousLog := model.LOG_DB
	model.DB = db
	// 非拆库部署时 LOG_DB 与主库是同一个；报表读日志走 LOG_DB。
	model.LOG_DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
		model.LOG_DB = previousLog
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
	previousLog := model.LOG_DB
	model.DB = db
	// 非拆库部署时 LOG_DB 与主库是同一个；报表读日志走 LOG_DB。
	model.LOG_DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
		model.LOG_DB = previousLog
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

// 用户维度：日志里记录的折扣优先于「现在」的折扣表，折扣改过以后历史流水也不会算错。
func TestGrossMarginUserDimensionUsesLoggedDiscount(t *testing.T) {
	path := t.TempDir() + "/margin_user.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	previous := model.DB
	previousLog := model.LOG_DB
	model.DB = db
	// 非拆库部署时 LOG_DB 与主库是同一个；报表读日志走 LOG_DB。
	model.LOG_DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
		model.LOG_DB = previousLog
	})
	if err := db.AutoMigrate(&model.Log{}, &model.ChannelModelCost{}, &model.UserModelDiscount{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE channels (id bigint, name varchar(191))").Error; err != nil {
		t.Fatalf("建渠道表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO channels (id, name) VALUES (5, 'xmrc-5')").Error; err != nil {
		t.Fatalf("插入渠道失败: %v", err)
	}

	now := time.Now().Unix()
	// user 7 请求时折扣是 0.8（原价 200，实收 160），现在表里已经被改成 0.5。
	// user 9 没有客户折扣，只有分组倍率 0.9（原价 100，实收 90）。
	logs := []model.Log{
		{ChannelId: 5, ModelName: "m5", UserId: 7, CreatedAt: now - 40, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 20, Quota: 80, Other: `{"user_discounts":{"ratio":0.8}}`},
		{ChannelId: 5, ModelName: "m5", UserId: 7, CreatedAt: now - 30, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 20, Quota: 80, Other: `{"user_discounts":{"ratio":0.8}}`},
		{ChannelId: 5, ModelName: "m5", UserId: 9, CreatedAt: now - 20, Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 20, Quota: 90, Other: `{"group_ratio":0.9}`},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("插入日志失败: %v", err)
	}
	if err := db.Create(&model.UserModelDiscount{UserId: 7, ModelName: "m5", DiscountRatio: 0.5, Enabled: true}).Error; err != nil {
		t.Fatalf("插入折扣失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 5, ModelName: "m5", CostMode: model.ChannelCostModeRatio, CostRatio: 0.4}).Error; err != nil {
		t.Fatalf("插入成本失败: %v", err)
	}

	detail, err := GetGrossMarginReportWithFilter(GrossMarginFilter{Start: now - 3600, End: now + 10, Dimension: GrossMarginDimensionChannelUser})
	if err != nil {
		t.Fatalf("生成明细报表失败: %v", err)
	}
	if len(detail.Items) != 2 {
		t.Fatalf("渠道×模型×用户期望 2 行，实际 %d", len(detail.Items))
	}
	var user7, user9 *GrossMarginRow
	for i := range detail.Items {
		switch detail.Items[i].UserId {
		case 7:
			user7 = &detail.Items[i]
		case 9:
			user9 = &detail.Items[i]
		}
	}
	if user7 == nil || user9 == nil {
		t.Fatalf("明细缺少用户行: %+v", detail.Items)
	}
	// user7：原价 200（日志 0.8 折），成本 200×0.4=80，实收 160，毛利 80。
	if user7.ListQuota != 200 || user7.RevenueQuota != 160 || user7.CostQuota != 80 || user7.GrossQuota != 80 {
		t.Fatalf("user7 期望 原价200/收入160/成本80/毛利80，实际 %d/%d/%d/%d", user7.ListQuota, user7.RevenueQuota, user7.CostQuota, user7.GrossQuota)
	}
	if diff := user7.DiscountRatio - 0.8; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("user7 生效折扣期望 0.8，实际 %f", user7.DiscountRatio)
	}
	// user9：原价 100（分组 0.9），成本 40，实收 90，毛利 50。
	if user9.ListQuota != 100 || user9.CostQuota != 40 || user9.GrossQuota != 50 {
		t.Fatalf("user9 期望 原价100/成本40/毛利50，实际 %d/%d/%d", user9.ListQuota, user9.CostQuota, user9.GrossQuota)
	}

	// 渠道维度把它折叠成一行，累加口径必须一致。
	channel, err := GetGrossMarginReportWithFilter(GrossMarginFilter{Start: now - 3600, End: now + 10, Dimension: GrossMarginDimensionChannel})
	if err != nil {
		t.Fatalf("生成渠道报表失败: %v", err)
	}
	if len(channel.Items) != 1 {
		t.Fatalf("渠道维度期望 1 行，实际 %d", len(channel.Items))
	}
	if channel.Items[0].RevenueQuota != 250 || channel.Items[0].CostQuota != 120 || channel.Items[0].GrossQuota != 130 {
		t.Fatalf("渠道汇总期望 250/120/130，实际 %d/%d/%d", channel.Items[0].RevenueQuota, channel.Items[0].CostQuota, channel.Items[0].GrossQuota)
	}
	if channel.TotalListQuota != 300 || channel.TotalRevenueQuota != 250 {
		t.Fatalf("渠道汇总原价/收入期望 300/250，实际 %d/%d", channel.TotalListQuota, channel.TotalRevenueQuota)
	}

	// 按用户过滤 + 用户维度：只出被点的那个客户。
	only7, err := GetGrossMarginReportWithFilter(GrossMarginFilter{Start: now - 3600, End: now + 10, UserId: 7, Dimension: GrossMarginDimensionUser})
	if err != nil {
		t.Fatalf("生成用户报表失败: %v", err)
	}
	if len(only7.Items) != 1 || only7.Items[0].UserId != 7 || only7.Items[0].CostQuota != 80 {
		t.Fatalf("用户维度过滤结果不对: %+v", only7.Items)
	}
}
