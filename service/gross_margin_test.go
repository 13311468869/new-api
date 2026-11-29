package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
