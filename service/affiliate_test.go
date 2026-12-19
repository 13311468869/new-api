package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupAffiliateDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := t.TempDir() + "/affiliate.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开 sqlite 失败: %v", err)
	}
	previous := model.DB
	previousLog := model.LOG_DB
	model.DB = db
	model.LOG_DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previous
		model.LOG_DB = previousLog
	})
	if err := db.AutoMigrate(&model.User{}, &model.Log{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestAffiliateCustomersAndUsage(t *testing.T) {
	db := setupAffiliateDB(t)

	// inviter 1 有两个客户（u10/u11），inviter 2 有一个客户（u12）。
	users := []model.User{
		{Id: 1, Username: "boss", AffCode: "B001", Quota: 100},
		{Id: 2, Username: "other", AffCode: "B002", Quota: 100},
		{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1, Quota: 5000, Status: 1, CreatedAt: 100},
		{Id: 11, Username: "custB", AffCode: "C011", InviterId: 1, Quota: 7000, Status: 1, CreatedAt: 200},
		{Id: 12, Username: "custC", AffCode: "C012", InviterId: 2, Quota: 9000, Status: 1, CreatedAt: 300},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}

	start, _, err := MonthRange("2026-12")
	if err != nil {
		t.Fatalf("月份区间失败: %v", err)
	}
	inMonth := start + 3600
	prevMonth := start - 86400*10
	logs := []model.Log{
		{UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 1000, PromptTokens: 10, CompletionTokens: 5, CreatedAt: inMonth},
		{UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 2000, PromptTokens: 20, CompletionTokens: 10, CreatedAt: inMonth + 100},
		{UserId: 10, Type: model.LogTypeConsume, ModelName: "m-b", Quota: 3000, PromptTokens: 30, CompletionTokens: 15, CreatedAt: inMonth + 200},
		{UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 4000, CreatedAt: prevMonth}, // 上月不计入
		{UserId: 11, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 500, CreatedAt: inMonth + 500},
		{UserId: 12, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 600, CreatedAt: inMonth + 600},
		{UserId: 10, Type: 1, ModelName: "m-a", Quota: 7000, CreatedAt: inMonth + 700}, // 非消费日志不计入
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}

	customers, total, err := GetAffiliateCustomers(1, "2026-12", 1, 20)
	if err != nil {
		t.Fatalf("查询客户失败: %v", err)
	}
	if total != 2 || len(customers) != 2 {
		t.Fatalf("期望 2 个客户，得到 total=%d len=%d", total, len(customers))
	}
	byId := map[int]AffiliateCustomer{}
	for _, c := range customers {
		byId[c.UserId] = c
	}
	if c := byId[10]; c.MonthRequests != 3 || c.MonthQuota != 6000 {
		t.Fatalf("客户 10 本月应为 3 次/6000 额度，得到 %d/%d", c.MonthRequests, c.MonthQuota)
	}
	if c := byId[11]; c.MonthRequests != 1 || c.MonthQuota != 500 {
		t.Fatalf("客户 11 本月应为 1 次/500 额度，得到 %d/%d", c.MonthRequests, c.MonthQuota)
	}
	if byId[10].Quota != 5000 || byId[11].Quota != 7000 {
		t.Fatalf("余额应直接取 users.quota，得到 %d/%d", byId[10].Quota, byId[11].Quota)
	}
	if _, ok := byId[12]; ok {
		t.Fatalf("客户 12 属于其他推荐人，不应出现")
	}

	usage, err := GetAffiliateCustomerUsage(1, 10, "2026-12")
	if err != nil {
		t.Fatalf("查询模型消费失败: %v", err)
	}
	if len(usage) != 2 {
		t.Fatalf("期望 2 个模型，得到 %d", len(usage))
	}
	if usage[0].ModelName != "m-b" || usage[0].Quota != 3000 || usage[0].Requests != 1 {
		t.Fatalf("排序或聚合不对: %+v", usage[0])
	}
	if usage[1].ModelName != "m-a" || usage[1].Quota != 3000 || usage[1].Requests != 2 {
		t.Fatalf("m-a 应为 2 次/3000，得到 %+v", usage[1])
	}
	if usage[1].PromptTokens != 30 || usage[1].CompletionTokens != 15 {
		t.Fatalf("token 聚合不对: %+v", usage[1])
	}

	// 越权：inviter 1 不能查 inviter 2 的客户
	if _, err := GetAffiliateCustomerUsage(1, 12, "2026-12"); err == nil {
		t.Fatalf("越权查询应当报错")
	}
}

func TestAffiliateCustomersPagingAndEmpty(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&[]model.User{
		{Id: 1, Username: "boss", AffCode: "B001"},
		{Id: 20, Username: "c1", AffCode: "C020", InviterId: 1, CreatedAt: 100},
		{Id: 21, Username: "c2", AffCode: "C021", InviterId: 1, CreatedAt: 200},
		{Id: 22, Username: "c3", AffCode: "C022", InviterId: 1, CreatedAt: 300},
	}).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}
	page1, total, err := GetAffiliateCustomers(1, "", 1, 2)
	if err != nil {
		t.Fatalf("分页查询失败: %v", err)
	}
	if total != 3 || len(page1) != 2 {
		t.Fatalf("期望 total=3 len=2，得到 %d/%d", total, len(page1))
	}
	if page1[0].UserId != 22 {
		t.Fatalf("应按注册时间倒序，首行应为 22，得到 %d", page1[0].UserId)
	}
	page2, _, err := GetAffiliateCustomers(1, "", 2, 2)
	if err != nil || len(page2) != 1 || page2[0].UserId != 20 {
		t.Fatalf("第二页应只剩 20，得到 %v err=%v", page2, err)
	}
	none, total2, err := GetAffiliateCustomers(99, "", 1, 20)
	if err != nil || total2 != 0 || len(none) != 0 {
		t.Fatalf("无客户时应为空，得到 total=%d len=%d err=%v", total2, len(none), err)
	}
}

func TestAffiliateSummary(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&[]model.User{
		{Id: 1, Username: "boss", AffCode: "B001"},
		{Id: 30, Username: "s1", AffCode: "C030", InviterId: 1, CreatedAt: 100},
		{Id: 31, Username: "s2", AffCode: "C031", InviterId: 1, CreatedAt: 200},
		{Id: 32, Username: "s3", AffCode: "C032", InviterId: 1, CreatedAt: 300},
		{Id: 33, Username: "other", AffCode: "C033", InviterId: 2, CreatedAt: 400},
	}).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}
	start, _, err := MonthRange("2026-12")
	if err != nil {
		t.Fatalf("月份区间失败: %v", err)
	}
	inMonth := start + 3600
	prevMonth := start - 86400*10
	logs := []model.Log{
		{UserId: 30, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 1000, CreatedAt: inMonth},
		{UserId: 30, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 2000, CreatedAt: inMonth + 10},
		{UserId: 31, Type: model.LogTypeConsume, ModelName: "m-b", Quota: 500, CreatedAt: inMonth + 20},
		{UserId: 32, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 9000, CreatedAt: prevMonth}, // 上月不计
		{UserId: 33, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 7000, CreatedAt: inMonth},   // 他人客户不计
		{UserId: 30, Type: 1, ModelName: "m-a", Quota: 8000, CreatedAt: inMonth},                      // 非消费不计
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}

	summary, err := GetAffiliateSummary(1, "2026-12")
	if err != nil {
		t.Fatalf("汇总失败: %v", err)
	}
	if summary.TotalCustomers != 3 {
		t.Fatalf("客户数应为 3，得到 %d", summary.TotalCustomers)
	}
	if summary.ActiveCustomers != 2 {
		t.Fatalf("有消费客户应为 2，得到 %d", summary.ActiveCustomers)
	}
	if summary.MonthRequests != 3 || summary.MonthQuota != 3500 {
		t.Fatalf("本月应为 3 次/3500，得到 %d/%d", summary.MonthRequests, summary.MonthQuota)
	}

	empty, err := GetAffiliateSummary(99, "2026-12")
	if err != nil {
		t.Fatalf("空汇总失败: %v", err)
	}
	if empty.TotalCustomers != 0 || empty.MonthQuota != 0 || empty.ActiveCustomers != 0 {
		t.Fatalf("无客户时汇总应全 0，得到 %+v", empty)
	}
	if _, err := GetAffiliateSummary(0, "2026-12"); err == nil {
		t.Fatalf("非法推荐人应报错")
	}
}
