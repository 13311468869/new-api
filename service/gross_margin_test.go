package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestComputeCostQuota(t *testing.T) {
	// 与真实账单对齐：deepseek-v4-1-flash 80 输入 + 72 输出，基准配额 184，
	// 客户 5.6 折实收 103，上游 5 折成本 92，毛利 11。
	ratioCfg := &model.ChannelModelCost{ChannelId: 1, ModelName: "deepseek-v4-1-flash", CostMode: model.ChannelCostModeRatio, CostRatio: 0.5}
	cost, ok := ComputeCostQuota(ratioCfg, 1, 4, true, 80, 72)
	if !ok {
		t.Fatal("ratio 模式应能算出成本")
	}
	if cost != 92 {
		t.Fatalf("期望成本 92，实际 %d", cost)
	}

	// 未配置模型倍率时不能瞎算，必须返回 ok=false。
	if _, ok := ComputeCostQuota(ratioCfg, 37.5, 4, false, 80, 72); ok {
		t.Fatal("缺少模型倍率时不应给出成本")
	}

	// 绝对单价模式：1000 输入 + 500 输出，输入 $0.1/1M、输出 $0.4/1M。
	priceCfg := &model.ChannelModelCost{ChannelId: 2, ModelName: "kimi-k3.1-pro", CostMode: model.ChannelCostModePrice, InputPrice: 0.1, OutputPrice: 0.4}
	cost, ok = ComputeCostQuota(priceCfg, 0, 0, false, 1000, 500)
	if !ok {
		t.Fatal("price 模式应能算出成本")
	}
	// (1000*0.1 + 500*0.4) / 1e6 * 500000 = 150
	if cost != 150 {
		t.Fatalf("期望成本 150，实际 %d", cost)
	}

	// 未配置成本的行必须标记为无成本，报表里不能伪造毛利。
	if _, ok := ComputeCostQuota(nil, 1, 4, true, 80, 72); ok {
		t.Fatal("未配置渠道成本时不应给出成本")
	}

	// 零用量不产生成本。
	if cost, ok := ComputeCostQuota(ratioCfg, 1, 4, true, 0, 0); !ok || cost != 0 {
		t.Fatalf("零用量期望 0，实际 %d ok=%v", cost, ok)
	}

	// 换算基底核对：QuotaPerUnit 必须与账单口径一致。
	if common.QuotaPerUnit != 500000 {
		t.Fatalf("QuotaPerUnit 期望 500000，实际 %v，毛利换算会整体失真", common.QuotaPerUnit)
	}
}

// 表达式计费模型没有 ModelRatio，必须能从 billing_expr 里读出官方单价，才能按折扣算进价。
func TestParseExprUnitPrices(t *testing.T) {
	in, out, ok := parseExprUnitPrices(`tier("base", p * 13 + c * 68 + cr * 1.3)`)
	if !ok || in != 13 || out != 68 {
		t.Fatalf("kimi 表达式期望 (13,68)，实际 (%v,%v) ok=%v", in, out, ok)
	}

	// 图片/视频表达式用任务计量变量，没有 token 单价，不能瞎算。
	if _, _, ok := parseExprUnitPrices(`tier("image", u("images_above_1_5k") * 0.12)`); ok {
		t.Fatal("图片表达式不应解析出 token 单价")
	}

	// 只有输入单价、没有输出单价，也不能算。
	if _, _, ok := parseExprUnitPrices(`tier("base", p * 1)`); ok {
		t.Fatal("缺少输出单价时不应给出结果")
	}

	// cr 不能被误当成 c。
	if _, _, ok := parseExprUnitPrices(`tier("base", p * 1 + cr * 2)`); ok {
		t.Fatal("cr 系数不应被当成输出单价")
	}
}

// 出价折扣是客户折扣口径：没配客户折扣显示 1，配了才显示配置值。
func TestBidDiscountRatioUsesCustomerDiscount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/bid_discount.db"), &gorm.Config{})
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
	if err := db.AutoMigrate(
		&model.ChannelModelCost{},
		&model.ChannelModelCostHistory{},
		&model.UserModelDiscount{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	aggs := []logCostAgg{{
		ChannelId: 1, ModelName: "wan3.0-video", UserId: 10,
		DiscountRatio: 1, GroupRatio: 1, Requests: 1, RevenueQuota: 100,
	}}
	filter := GrossMarginFilter{Start: 1, End: 2, Dimension: GrossMarginDimensionUser}
	report := buildGrossMarginReport(filter, aggs)
	if len(report.Items) != 1 || report.Items[0].BidDiscountRatio != 1 {
		t.Fatalf("未配置客户折扣时应显示 1，实际 %+v", report.Items)
	}

	if err := db.Create(&model.UserModelDiscount{
		UserId: 10, ModelName: "wan3.0-video", DiscountRatio: 0.35, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("写客户折扣失败: %v", err)
	}
	report = buildGrossMarginReport(filter, aggs)
	if len(report.Items) != 1 || report.Items[0].BidDiscountRatio != 0.35 {
		t.Fatalf("配置客户折扣后应显示 0.35，实际 %+v", report.Items)
	}
}
