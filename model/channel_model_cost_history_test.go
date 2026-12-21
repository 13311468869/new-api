package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 编辑历史快照只能改这条审计记录本身，不能顺带改当前生效进价。
func TestUpdateChannelModelCostHistoryKeepsCurrentCost(t *testing.T) {
	path := t.TempDir() + "/cost_history_edit.db"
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
	if err := db.AutoMigrate(&ChannelModelCost{}, &ChannelModelCostHistory{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	current := ChannelModelCost{
		ChannelId:   1,
		ModelName:   "deepseek-v4-1-flash",
		CostMode:    ChannelCostModeRatio,
		CostRatio:   0.32,
		Remark:      "当前生效",
		UpdatedTime: 100,
	}
	if err := db.Create(&current).Error; err != nil {
		t.Fatalf("插入当前进价失败: %v", err)
	}
	history := ChannelModelCostHistory{
		ChannelId:     1,
		ModelName:     "deepseek-v4-1-flash",
		CostMode:      ChannelCostModeRatio,
		CostRatio:     0.32,
		Remark:        "原始快照",
		EffectiveTime: 100,
		CreatedTime:   200,
	}
	if err := db.Create(&history).Error; err != nil {
		t.Fatalf("插入历史快照失败: %v", err)
	}

	updated, err := UpdateChannelModelCostHistory(history.Id, &ChannelModelCostHistory{
		CostMode:      ChannelCostModeRatio,
		CostRatio:     0.3,
		Remark:        "  修正快照  ",
		EffectiveTime: 900,
	})
	if err != nil {
		t.Fatalf("编辑历史失败: %v", err)
	}
	if updated.CostRatio != 0.3 || updated.Remark != "修正快照" || updated.EffectiveTime != 900 {
		t.Fatalf("历史快照未按预期更新: %+v", updated)
	}
	if updated.ChannelId != history.ChannelId || updated.ModelName != history.ModelName {
		t.Fatalf("历史快照的渠道/模型不应被改动: %+v", updated)
	}

	var reloaded ChannelModelCostHistory
	if err := db.Where("id = ?", history.Id).First(&reloaded).Error; err != nil {
		t.Fatalf("重读历史失败: %v", err)
	}
	if reloaded.CostRatio != 0.3 || reloaded.Remark != "修正快照" {
		t.Fatalf("历史快照落库不一致: %+v", reloaded)
	}

	var currentAfter ChannelModelCost
	if err := db.Where("channel_id = ? AND model_name = ?", 1, "deepseek-v4-1-flash").First(&currentAfter).Error; err != nil {
		t.Fatalf("重读当前进价失败: %v", err)
	}
	if currentAfter.CostRatio != 0.32 || currentAfter.Remark != "当前生效" {
		t.Fatalf("当前生效进价被历史编辑影响: %+v", currentAfter)
	}

	// 非法输入要拒绝。
	if _, err := UpdateChannelModelCostHistory(history.Id, &ChannelModelCostHistory{CostMode: "xxx", EffectiveTime: 1}); err == nil {
		t.Fatalf("非法成本模式应报错")
	}
	if _, err := UpdateChannelModelCostHistory(history.Id, &ChannelModelCostHistory{CostMode: ChannelCostModeRatio, CostRatio: -1, EffectiveTime: 1}); err == nil {
		t.Fatalf("负折扣应报错")
	}
	if _, err := UpdateChannelModelCostHistory(99999, &ChannelModelCostHistory{CostMode: ChannelCostModeRatio, EffectiveTime: 1}); err == nil {
		t.Fatalf("不存在的历史记录应报错")
	}
}
