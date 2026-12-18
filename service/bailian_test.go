package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newBailianTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := t.TempDir() + "/bailian.db"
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
	if err := db.AutoMigrate(&model.BailianApiKey{}, &model.BailianTaskLog{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	InvalidateBailianBillCache()
	return db
}

func TestBailianDiscountsRoundTrip(t *testing.T) {
	encoded, err := model.EncodeBailianModelDiscounts(map[string]float64{
		"happywan":       0.63,
		"happywan-prime": 0.68,
		"":               0.5, // 空模型名应被忽略
		"bad":            -1,  // 非 (0,1] 应被忽略
	})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	parsed := model.ParseBailianModelDiscounts(encoded)
	if len(parsed) != 2 {
		t.Fatalf("期望 2 条有效折扣，实际 %d: %s", len(parsed), encoded)
	}
	if parsed["happywan"] != 0.63 || parsed["happywan-prime"] != 0.68 {
		t.Fatalf("折扣值不一致: %#v", parsed)
	}
	if len(model.ParseBailianModelDiscounts("")) != 0 {
		t.Fatalf("空串应解析为空")
	}
	if len(model.ParseBailianModelDiscounts("{bad json")) != 0 {
		t.Fatalf("非法 JSON 应解析为空")
	}
}

func TestBailianKeyMaskAndValidate(t *testing.T) {
	if masked := model.MaskBailianApiKey("sk-abcdef123456"); masked == "sk-abcdef123456" {
		t.Fatalf("掩码不应回显明文: %s", masked)
	}
	if model.MaskBailianApiKey("") != "" {
		t.Fatalf("空 Key 应返回空")
	}
	if err := model.ValidateBailianKeyId("9483311"); err != nil {
		t.Fatalf("合法 Key ID 被拒: %v", err)
	}
	if err := model.ValidateBailianKeyId("sk-xxx"); err == nil {
		t.Fatalf("明文 Key 应被拒绝")
	}
	if err := model.ValidateBailianKeyId("  "); err == nil {
		t.Fatalf("空 Key ID 应被拒绝")
	}
}

func TestBailianTaskUsageParse(t *testing.T) {
	raw := `{"resolution":"720P","aspect_ratio":"16:9","fps":24,"input_seconds":0,"output_seconds":6,"amount":2.88,"original":3.6,"customer_price":2.23,"discount":"0.62","collected_at":"2026-12-18 15:49"}`
	usage := model.ParseBailianTaskUsage(raw)
	if usage.Resolution != "720P" || usage.AspectRatio != "16:9" {
		t.Fatalf("分辨率/画幅解析错误: %#v", usage)
	}
	if usage.Fps == nil || *usage.Fps != 24 {
		t.Fatalf("fps 解析错误: %#v", usage.Fps)
	}
	if usage.Amount == nil || *usage.Amount != 2.88 {
		t.Fatalf("amount 解析错误: %#v", usage.Amount)
	}
	// discount 在历史数据里是字符串，必须能解析出来。
	if usage.Discount != 0.62 {
		t.Fatalf("字符串折扣解析错误: %v", usage.Discount)
	}
	if usage.CollectedAt == "" {
		t.Fatalf("采集时间缺失")
	}
	empty := model.ParseBailianTaskUsage(`{"collected_at":"2026-12-18 15:49"}`)
	if empty.Amount != nil {
		t.Fatalf("无金额时不应产生金额")
	}
}

func TestBuildBailianOverviewFromTaskLogs(t *testing.T) {
	db := newBailianTestDB(t)
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)

	keys := []model.BailianApiKey{
		{KeyId: "9483311", Note: "百炼--主力key2", Budget: 100, ModelDiscounts: `{"happywan":0.63}`, ApiKey: "sk-test-0001", UpdatedTime: now.Unix(), Provider: "bailian"},
		{KeyId: "9449992", Note: "备用 key", Budget: 0, ModelDiscounts: "{}", UpdatedTime: now.Unix(), Provider: "bailian"},
	}
	for index := range keys {
		if err := db.Create(&keys[index]).Error; err != nil {
			t.Fatalf("插入 Key 失败: %v", err)
		}
	}

	tasks := []model.BailianTaskLog{
		{TaskId: "t1", KeyId: "9483311", Model: "happywan", Status: "SUCCEEDED", CreatedAt: now.Unix(),
			UsageRaw: `{"resolution":"720P","output_seconds":6,"amount":2.88,"original":3.6,"customer_price":2.23,"discount":"0.62"}`},
		{TaskId: "t2", KeyId: "9483311", Model: "happywan", Status: "SUCCEEDED", CreatedAt: now.Unix(),
			UsageRaw: `{"resolution":"480P","output_seconds":10,"amount":2.4,"original":3,"customer_price":1.86,"discount":"0.62"}`},
		{TaskId: "t3", KeyId: "9449992", Model: "happywan", Status: "SUCCEEDED", CreatedAt: now.Unix(),
			UsageRaw: `{"resolution":"720P","output_seconds":2,"amount":1,"original":1.5}`},
		// 上个月的记录必须被排除。
		{TaskId: "t4", KeyId: "9483311", Model: "happywan", Status: "SUCCEEDED", CreatedAt: monthStart.Add(-time.Hour).Unix(),
			UsageRaw: `{"resolution":"720P","output_seconds":1,"amount":9,"original":9}`},
	}
	for index := range tasks {
		if err := db.Create(&tasks[index]).Error; err != nil {
			t.Fatalf("插入任务失败: %v", err)
		}
	}

	month := now.Format("2006-01")
	overview, err := BuildBailianOverview(month, false)
	if err != nil {
		t.Fatalf("生成总览失败: %v", err)
	}
	if overview.KeyCount != 2 {
		t.Fatalf("Key 数量应为 2，实际 %d", overview.KeyCount)
	}
	if overview.Warning == "" {
		t.Fatalf("没有账单时应给出提示")
	}

	byId := make(map[string]BailianKeyItem, len(overview.Keys))
	for _, item := range overview.Keys {
		byId[item.KeyId] = item
	}

	main, ok := byId["9483311"]
	if !ok {
		t.Fatalf("缺少 9483311")
	}
	// 5.28 = 2.88 + 2.4，不含上个月的 9。
	if main.Used != 5.28 {
		t.Fatalf("9483311 已用应为 5.28，实际 %v", main.Used)
	}
	if main.Ratio != 5.28 {
		t.Fatalf("9483311 占比应为 5.28%%，实际 %v", main.Ratio)
	}
	if main.Status != BailianStatusNormal {
		t.Fatalf("9483311 状态应为正常，实际 %s", main.Status)
	}
	if !main.HasKey || main.ApiKeyMasked == "" || main.ApiKeyMasked == "sk-test-0001" {
		t.Fatalf("明文 Key 掩码不正确: %#v", main)
	}
	if len(main.Models) != 1 || main.Models[0].Model != "happywan" {
		t.Fatalf("模型明细不正确: %#v", main.Models)
	}
	if len(main.Models[0].Specs) != 2 {
		t.Fatalf("应按分辨率分成 2 条规格，实际 %d", len(main.Models[0].Specs))
	}
	if !main.Models[0].HasDiscount || main.Models[0].Discount != 0.63 {
		t.Fatalf("折扣未生效: %#v", main.Models[0])
	}
	// 客户价 = 原价 6.6 × 0.63。
	if main.Models[0].CustomerPrice != 4.158 {
		t.Fatalf("客户价应为 4.158，实际 %v", main.Models[0].CustomerPrice)
	}

	spare := byId["9449992"]
	if spare.Status != BailianStatusNoBudget {
		t.Fatalf("未设预算状态错误: %s", spare.Status)
	}
	if spare.Used != 1 {
		t.Fatalf("备用 Key 已用应为 1，实际 %v", spare.Used)
	}
}

func TestBailianTaskPaginationAndFilters(t *testing.T) {
	db := newBailianTestDB(t)
	now := time.Now().Unix()
	for _, task := range []model.BailianTaskLog{
		{TaskId: "a1", KeyId: "K1", Model: "happywan", Status: "SUCCEEDED", SubmitTime: "2026-12-18 15:00:01", CreatedAt: now},
		{TaskId: "a2", KeyId: "K1", Model: "happywan", Status: "FAILED", SubmitTime: "2026-12-18 15:00:02", CreatedAt: now},
		{TaskId: "b1", KeyId: "K2", Model: "wan3.0-video", Status: "RUNNING", SubmitTime: "2026-12-18 15:00:03", CreatedAt: now},
	} {
		copied := task
		if err := db.Create(&copied).Error; err != nil {
			t.Fatalf("插入失败: %v", err)
		}
	}

	page, err := model.ListBailianTaskLogs(model.BailianTaskFilter{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("分页结果错误: total=%d len=%d", page.Total, len(page.Items))
	}
	if page.Items[0].TaskId != "b1" {
		t.Fatalf("应按提交时间倒序，首条为 b1，实际 %s", page.Items[0].TaskId)
	}

	failed, err := model.ListBailianTaskLogs(model.BailianTaskFilter{Status: "failed", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if failed.Total != 1 || failed.Items[0].TaskId != "a2" {
		t.Fatalf("状态筛选错误: %#v", failed.Items)
	}

	search, err := model.ListBailianTaskLogs(model.BailianTaskFilter{Search: "wan3.0", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if search.Total != 1 || search.Items[0].KeyId != "K2" {
		t.Fatalf("搜索筛选错误: %#v", search.Items)
	}
}

func TestBailianBillParsing(t *testing.T) {
	body := map[string]any{
		"Data": map[string]any{
			"NextToken": "token-1",
			"Items": []any{
				map[string]any{
					"InstanceID":        "inst-1",
					"InstanceName":      "百炼--主力key2",
					"BillingItem":       "happywan 720p 输出时长",
					"Usage":             "6",
					"UsageUnit":         "秒",
					"PretaxGrossAmount": "3.6",
					"PretaxAmount":      "2.88",
				},
			},
		},
	}
	items, token, err := parseInstanceBillBody(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if token != "token-1" || len(items) != 1 {
		t.Fatalf("解析结果错误: token=%s len=%d", token, len(items))
	}
	if items[0].Amount != 2.88 || items[0].Original != 3.6 || items[0].Usage != 6 {
		t.Fatalf("金额解析错误: %#v", items[0])
	}

	modelName, direction, resolution, _ := parseBailianBillingItem(items[0])
	if modelName != "happywan" {
		t.Fatalf("模型识别错误: %q", modelName)
	}
	if direction != "输出" {
		t.Fatalf("方向识别错误: %q", direction)
	}
	if resolution != "720P" {
		t.Fatalf("分辨率识别错误: %q", resolution)
	}

	keys := []model.BailianApiKey{
		{KeyId: "9483311", Note: "百炼--主力key2", ModelDiscounts: `{"happywan":0.63}`},
	}
	totals := aggregateBailianBill(items, keys)
	if totals.used != 2.88 || totals.original != 3.6 {
		t.Fatalf("账单总额错误: %#v", totals)
	}
	if len(totals.byKey["9483311"]) != 1 {
		t.Fatalf("账单未归属到 Key: %#v", totals.byKey)
	}
	if diff := totals.customer - 2.268; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("客户价错误: %v", totals.customer)
	}

	// 错误响应必须报错，不能当成功。
	if _, _, err := parseInstanceBillBody(map[string]any{"Code": "401", "Message": "SignatureDoesNotMatch"}); err == nil {
		t.Fatalf("错误响应应返回错误")
	}
}
