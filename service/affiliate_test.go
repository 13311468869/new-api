package service

import (
	"testing"
	"time"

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
	if err := db.AutoMigrate(&model.User{}, &model.Log{}, &model.UserModelDiscount{}, &model.ChannelMarginMonthly{}, &model.ChannelMarginMonthlyMeta{}, &model.ChannelModelCost{}, &model.ReferrerCommissionConfig{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	InvalidateGrossMarginCache()
	// 折扣明细查询会 LEFT JOIN channels，测试库补一张最小表。
	if err := db.Exec("CREATE TABLE IF NOT EXISTS channels (id integer primary key, name text, status integer)").Error; err != nil {
		t.Fatalf("建 channels 表失败: %v", err)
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
	// 故意留一批和月表不一致的消费日志：如果实现回退到 logs，下面的断言会失败。
	logs := []model.Log{
		{UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 9000, CreatedAt: inMonth},
		{UserId: 11, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 1000, CreatedAt: inMonth + 100},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}
	monthly := []model.ChannelMarginMonthly{
		{Month: "2026-12", ChannelId: 1, UserId: 10, ModelName: "m-a", Requests: 2, RevenueQuota: 3000, PromptTokens: 30, CompletionTokens: 15, DiscountRatio: 1, GroupRatio: 1},
		{Month: "2026-12", ChannelId: 2, UserId: 10, ModelName: "m-b", Requests: 1, RevenueQuota: 3000},
		{Month: "2026-12", ChannelId: 1, UserId: 11, ModelName: "m-a", Requests: 1, RevenueQuota: 500},
		{Month: "2026-12", ChannelId: 1, UserId: 12, ModelName: "m-a", Requests: 1, RevenueQuota: 600},
		{Month: "2026-11", ChannelId: 1, UserId: 10, ModelName: "m-a", Requests: 9, RevenueQuota: 9000},
	}
	if err := db.Create(&monthly).Error; err != nil {
		t.Fatalf("写入月表失败: %v", err)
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
	usageByModel := map[string]AffiliateModelUsage{}
	for _, row := range usage {
		usageByModel[row.ModelName] = row
	}
	if row := usageByModel["m-b"]; row.Quota != 3000 || row.Requests != 1 {
		t.Fatalf("m-b 应为 1 次/3000，得到 %+v", row)
	}
	if row := usageByModel["m-a"]; row.Quota != 3000 || row.Requests != 2 {
		t.Fatalf("m-a 应为 2 次/3000，得到 %+v", row)
	}
	if row := usageByModel["m-a"]; row.PromptTokens != 30 || row.CompletionTokens != 15 {
		t.Fatalf("token 聚合不对: %+v", row)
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
	// 留一条与月表不一致的日志，确认汇总不再读 logs。
	if err := db.Create(&model.Log{
		UserId: 30, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 9000, CreatedAt: inMonth,
	}).Error; err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}
	monthly := []model.ChannelMarginMonthly{
		{Month: "2026-12", ChannelId: 1, UserId: 30, ModelName: "m-a", Requests: 2, RevenueQuota: 3000},
		{Month: "2026-12", ChannelId: 1, UserId: 31, ModelName: "m-b", Requests: 1, RevenueQuota: 500},
		{Month: "2026-11", ChannelId: 1, UserId: 32, ModelName: "m-a", Requests: 1, RevenueQuota: 9000},
		{Month: "2026-12", ChannelId: 1, UserId: 33, ModelName: "m-a", Requests: 1, RevenueQuota: 7000},
	}
	if err := db.Create(&monthly).Error; err != nil {
		t.Fatalf("写入月表失败: %v", err)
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

func TestAffiliateCustomerDiscounts(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&[]model.User{
		{Id: 1, Username: "boss", AffCode: "B001"},
		{Id: 2, Username: "other", AffCode: "B002"},
		{Id: 40, Username: "c40", AffCode: "C040", InviterId: 1, CreatedAt: 100},
		{Id: 41, Username: "c41", AffCode: "C041", InviterId: 1, CreatedAt: 200},
		{Id: 42, Username: "c42", AffCode: "C042", InviterId: 2, CreatedAt: 300},
	}).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}
	if err := db.Exec("INSERT INTO channels (id,name,status) VALUES (7,'主渠道',1)").Error; err != nil {
		t.Fatalf("写入渠道失败: %v", err)
	}
	discounts := []model.UserModelDiscount{
		{UserId: 40, ModelName: "*", DiscountRatio: 0.9, Enabled: true, Remark: "代理价"},
		{UserId: 40, ModelName: "m-a", DiscountRatio: 0.8, ChannelId: 7, Enabled: true},
		{UserId: 40, ModelName: "m-b", DiscountRatio: 0.5, Enabled: false},
		{UserId: 41, ModelName: "m-a", DiscountRatio: 0.7, Enabled: true},
		{UserId: 42, ModelName: "m-a", DiscountRatio: 0.6, Enabled: true},
	}
	if err := db.Create(&discounts).Error; err != nil {
		t.Fatalf("写入折扣失败: %v", err)
	}
	// GORM 对带 default 标签的字段会忽略零值，停用项需要显式落库。
	if err := db.Exec("UPDATE user_model_discounts SET enabled = 0 WHERE user_id = 40 AND model_name = 'm-b'").Error; err != nil {
		t.Fatalf("置停用失败: %v", err)
	}

	customers, total, err := GetAffiliateCustomers(1, "2026-12", 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("客户列表失败: total=%d err=%v", total, err)
	}
	byId := map[int]AffiliateCustomer{}
	for _, c := range customers {
		byId[c.UserId] = c
	}
	// 只统计启用项：c40 有 2 条启用（0.9/0.8），最低 0.8；c41 有 1 条 0.7
	if c := byId[40]; c.DiscountCount != 2 || c.MinDiscountRatio != 0.8 {
		t.Fatalf("c40 折扣概况应为 2 条/最低 0.8，得到 %d/%v", c.DiscountCount, c.MinDiscountRatio)
	}
	if c := byId[41]; c.DiscountCount != 1 || c.MinDiscountRatio != 0.7 {
		t.Fatalf("c41 折扣概况应为 1 条/0.7，得到 %d/%v", c.DiscountCount, c.MinDiscountRatio)
	}

	rows, err := GetAffiliateCustomerDiscounts(1, 40)
	if err != nil {
		t.Fatalf("查询客户折扣失败: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应返回 3 条（含停用项），得到 %d", len(rows))
	}
	if rows[0].ModelName != "*" || rows[0].Remark != "代理价" {
		t.Fatalf("排序应为 * 在前且带备注，得到 %+v", rows[0])
	}
	var sawChannel bool
	var sawDisabled bool
	for _, r := range rows {
		if r.ModelName == "m-a" && r.ChannelId == 7 && r.ChannelName == "主渠道" {
			sawChannel = true
		}
		if r.ModelName == "m-b" && !r.Enabled {
			sawDisabled = true
		}
	}
	if !sawChannel || !sawDisabled {
		t.Fatalf("渠道名或停用状态缺失: channel=%v disabled=%v", sawChannel, sawDisabled)
	}

	// 越权：inviter 1 不能查 inviter 2 的客户
	if _, err := GetAffiliateCustomerDiscounts(1, 42); err == nil {
		t.Fatalf("越权查询折扣应当报错")
	}
	if _, err := GetAffiliateCustomerDiscounts(0, 40); err == nil {
		t.Fatalf("非法推荐人应当报错")
	}
}

func TestSetAffiliateCustomerLowBalanceReminder(t *testing.T) {
	db := setupAffiliateDB(t)
	users := []model.User{
		{Id: 1, Username: "boss", AffCode: "B001"},
		{Id: 2, Username: "other", AffCode: "B002"},
		{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1, Quota: 100, Status: 1},
		{Id: 12, Username: "custC", AffCode: "C012", InviterId: 2, Quota: 100, Status: 1},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}

	if err := SetAffiliateCustomerLowBalanceReminder(1, 10, true, 10); err != nil {
		t.Fatalf("设置提醒阈值失败: %v", err)
	}
	var customer model.User
	if err := db.First(&customer, 10).Error; err != nil {
		t.Fatalf("读取客户失败: %v", err)
	}
	if customer.LowBalanceReminderThreshold != 5000000 {
		t.Fatalf("阈值换算错误，得到 %d", customer.LowBalanceReminderThreshold)
	}

	customers, _, err := GetAffiliateCustomers(1, "", 1, 20)
	if err != nil {
		t.Fatalf("查询客户失败: %v", err)
	}
	if len(customers) != 1 || customers[0].LowBalanceReminderThreshold != 5000000 {
		t.Fatalf("客户列表应返回提醒阈值，得到 %+v", customers)
	}

	if err := SetAffiliateCustomerLowBalanceReminder(1, 10, false, 0); err != nil {
		t.Fatalf("关闭提醒失败: %v", err)
	}
	if err := db.First(&customer, 10).Error; err != nil {
		t.Fatalf("读取客户失败: %v", err)
	}
	if customer.LowBalanceReminderThreshold != 0 {
		t.Fatalf("关闭后阈值应为 0，得到 %d", customer.LowBalanceReminderThreshold)
	}

	if err := SetAffiliateCustomerLowBalanceReminder(1, 10, true, 0); err == nil {
		t.Fatalf("启用时阈值为 0 应当报错")
	}
	if err := SetAffiliateCustomerLowBalanceReminder(1, 12, true, 10); err == nil {
		t.Fatalf("越权设置应当报错")
	}
}

func TestSendLowBalanceReminderEmailOncePerDay(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&model.User{Id: 1, Username: "boss", Email: "boss@example.com", AffCode: "B001", Status: 1}).Error; err != nil {
		t.Fatalf("写入推荐人失败: %v", err)
	}
	customer := model.User{
		Id:                          20,
		Username:                    "cust",
		Email:                       "cust@example.com",
		AffCode:                     "C020",
		InviterId:                   1,
		Quota:                       100,
		Status:                      1,
		LowBalanceReminderThreshold: 5000000,
	}
	if err := db.Create(&customer).Error; err != nil {
		t.Fatalf("写入客户失败: %v", err)
	}

	sent := 0
	receivers := make(map[string]int)
	previousSend := lowBalanceReminderSendEmail
	lowBalanceReminderSendEmail = func(subject, receiver, content string) error {
		sent++
		receivers[receiver]++
		return nil
	}
	t.Cleanup(func() { lowBalanceReminderSendEmail = previousSend })

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if err := sendLowBalanceReminderEmail(&customer, todayStart, now); err != nil {
		t.Fatalf("发送提醒失败: %v", err)
	}
	if sent != 2 {
		t.Fatalf("首次应给客户和推荐人各发 1 封，得到 %d", sent)
	}
	if receivers["cust@example.com"] != 1 || receivers["boss@example.com"] != 1 {
		t.Fatalf("收件人不正确: %+v", receivers)
	}
	var updated model.User
	if err := db.First(&updated, customer.Id).Error; err != nil {
		t.Fatalf("读取客户失败: %v", err)
	}
	if updated.LowBalanceReminderLastSentAt == 0 {
		t.Fatalf("发送后应记录提醒时间")
	}

	customer.LowBalanceReminderLastSentAt = updated.LowBalanceReminderLastSentAt
	if err := sendLowBalanceReminderEmail(&customer, todayStart, now); err != nil {
		t.Fatalf("重复发送失败: %v", err)
	}
	if sent != 2 {
		t.Fatalf("同一天不应重复发送，得到 %d", sent)
	}
}

func TestAffiliateNeverFallsBackToLogs(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&[]model.User{
		{Id: 1, Username: "boss", AffCode: "B001"},
		{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1, Quota: 5000, Status: 1, CreatedAt: 100},
	}).Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}
	start, _, err := MonthRange("2026-12")
	if err != nil {
		t.Fatalf("月份区间失败: %v", err)
	}
	if err := db.Create(&model.Log{
		UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", Quota: 6000, CreatedAt: start + 3600,
	}).Error; err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}

	// 月表没有该月数据时，显示 0，不回退到 logs 的 1 次/6000。
	customers, _, err := GetAffiliateCustomers(1, "2026-12", 1, 20)
	if err != nil {
		t.Fatalf("查询客户失败: %v", err)
	}
	if len(customers) != 1 || customers[0].MonthRequests != 0 || customers[0].MonthQuota != 0 {
		t.Fatalf("月表无数据时应为 0，得到 %+v", customers)
	}
	summary, err := GetAffiliateSummary(1, "2026-12")
	if err != nil {
		t.Fatalf("查询汇总失败: %v", err)
	}
	if summary.ActiveCustomers != 0 || summary.MonthRequests != 0 || summary.MonthQuota != 0 {
		t.Fatalf("月表无数据时汇总应为 0，得到 %+v", summary)
	}
	usage, err := GetAffiliateCustomerUsage(1, 10, "2026-12")
	if err != nil {
		t.Fatalf("查询模型消费失败: %v", err)
	}
	if len(usage) != 0 {
		t.Fatalf("月表无数据时模型消费应为空，得到 %+v", usage)
	}
}

func TestAffiliateCommissionUsesMonthlyGross(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&model.User{Id: 1, Username: "boss", AffCode: "B001", Quota: 100}).Error; err != nil {
		t.Fatalf("写入推荐人失败: %v", err)
	}
	if err := db.Create(&model.User{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1, Quota: 5000, Status: 1, CreatedAt: 100}).Error; err != nil {
		t.Fatalf("写入客户失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 7, ModelName: "m-a", CostMode: model.ChannelCostModeRatio, CostRatio: 0.5}).Error; err != nil {
		t.Fatalf("写入进价失败: %v", err)
	}
	start, _, err := MonthRange("2026-12")
	if err != nil {
		t.Fatalf("月份区间失败: %v", err)
	}
	// 日志故意写成更大的金额，确保毛利只读月表。
	if err := db.Create(&model.Log{
		UserId: 10, Type: model.LogTypeConsume, ModelName: "m-a", ChannelId: 7,
		Quota: 8000, CreatedAt: start + 3600,
	}).Error; err != nil {
		t.Fatalf("写入消费日志失败: %v", err)
	}
	if err := db.Create(&model.ChannelMarginMonthly{
		Month: "2026-12", ChannelId: 7, UserId: 10, ModelName: "m-a",
		Requests: 1, RevenueQuota: 1000, DiscountRatio: 1, GroupRatio: 1,
	}).Error; err != nil {
		t.Fatalf("写入月表失败: %v", err)
	}

	customers, _, err := GetAffiliateCustomers(1, "2026-12", 1, 20)
	if err != nil {
		t.Fatalf("查询客户失败: %v", err)
	}
	if len(customers) != 1 {
		t.Fatalf("期望 1 个客户，得到 %d", len(customers))
	}
	// 实收 1000，按 0.5 进价算成本 500，毛利 500；提成 500×25%×(1-6.9%)=116.375，四舍五入 116。
	if customers[0].MonthGrossQuota != 500 {
		t.Fatalf("毛利期望 500，实际 %d", customers[0].MonthGrossQuota)
	}
	if customers[0].MonthCommissionQuota != 116 {
		t.Fatalf("提成期望 116，实际 %d", customers[0].MonthCommissionQuota)
	}

	summary, err := GetAffiliateSummary(1, "2026-12")
	if err != nil {
		t.Fatalf("查询汇总失败: %v", err)
	}
	if summary.MonthGrossQuota != 500 || summary.MonthCommissionQuota != 116 {
		t.Fatalf("汇总毛利/提成期望 500/116，实际 %d/%d", summary.MonthGrossQuota, summary.MonthCommissionQuota)
	}
}

func TestAffiliateCommissionUsesReferrerConfig(t *testing.T) {
	db := setupAffiliateDB(t)
	if err := db.Create(&model.User{Id: 1, Username: "boss", AffCode: "B001", Quota: 100}).Error; err != nil {
		t.Fatalf("写入推荐人失败: %v", err)
	}
	if err := db.Create(&model.User{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1, Quota: 5000, Status: 1, CreatedAt: 100}).Error; err != nil {
		t.Fatalf("写入客户失败: %v", err)
	}
	if err := db.Create(&model.ChannelModelCost{ChannelId: 7, ModelName: "m-a", CostMode: model.ChannelCostModeRatio, CostRatio: 0.5}).Error; err != nil {
		t.Fatalf("写入进价失败: %v", err)
	}
	if err := db.Create(&model.ChannelMarginMonthly{
		Month: "2026-12", ChannelId: 7, UserId: 10, ModelName: "m-a",
		Requests: 1, RevenueQuota: 1000, DiscountRatio: 1, GroupRatio: 1,
	}).Error; err != nil {
		t.Fatalf("写入月表失败: %v", err)
	}
	if err := db.Create(&model.ReferrerCommissionConfig{
		ReferrerId: 1, TaxRate: 0.10, CommissionRate: 0.30, Remark: "test",
	}).Error; err != nil {
		t.Fatalf("写入推荐人配置失败: %v", err)
	}

	customers, _, err := GetAffiliateCustomers(1, "2026-12", 1, 20)
	if err != nil {
		t.Fatalf("查询客户失败: %v", err)
	}
	// 毛利 500，提成 500×30%×(1-10%)=135。
	if len(customers) != 1 || customers[0].MonthCommissionQuota != 135 {
		t.Fatalf("自定义费率提成期望 135，得到 %+v", customers)
	}
	summary, err := GetAffiliateSummary(1, "2026-12")
	if err != nil {
		t.Fatalf("查询汇总失败: %v", err)
	}
	if summary.CommissionRate != 0.30 || summary.CommissionTaxRate != 0.10 || summary.MonthCommissionQuota != 135 {
		t.Fatalf("汇总费率/提成期望 0.30/0.10/135，得到 %+v", summary)
	}
}
