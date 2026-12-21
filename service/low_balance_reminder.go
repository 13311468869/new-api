package service

import (
	"fmt"
	"html"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/bytedance/gopkg/util/gopool"
)

const (
	lowBalanceReminderCheckInterval = 30 * time.Minute
	lowBalanceReminderStartHour     = 9
	lowBalanceReminderBatchSize     = 200
)

var (
	lowBalanceReminderOnce      sync.Once
	lowBalanceReminderRunning   atomic.Bool
	lowBalanceReminderSendEmail = common.SendEmail
)

// StartLowBalanceReminderTask 每天检查一次被推荐人的余额：低于各自阈值时给被推荐人发一封提醒邮件。
// 同一用户同一天最多成功发送一次；任务只在 master 节点运行，避免多实例重复发送。
func StartLowBalanceReminderTask() {
	lowBalanceReminderOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			common.SysLog(common.LogText("low balance reminder task started: tick=%s, start_hour=%d", lowBalanceReminderCheckInterval, lowBalanceReminderStartHour))
			ticker := time.NewTicker(lowBalanceReminderCheckInterval)
			defer ticker.Stop()

			runLowBalanceReminderOnce()
			for range ticker.C {
				runLowBalanceReminderOnce()
			}
		})
	})
}

func runLowBalanceReminderOnce() {
	if !lowBalanceReminderRunning.CompareAndSwap(false, true) {
		return
	}
	defer lowBalanceReminderRunning.Store(false)

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), lowBalanceReminderStartHour, 0, 0, 0, now.Location())
	if now.Before(todayStart) {
		return
	}

	lastId := 0
	sent := 0
	failed := 0
	for {
		var users []model.User
		err := model.DB.
			Select("id", "username", "display_name", "email", "quota", "setting", "low_balance_reminder_threshold", "low_balance_reminder_last_sent_at").
			Where("status = ?", common.UserStatusEnabled).
			Where("low_balance_reminder_threshold > 0").
			Where("quota < low_balance_reminder_threshold").
			Where("low_balance_reminder_last_sent_at < ?", todayStart.Unix()).
			Where("id > ?", lastId).
			Order("id").
			Limit(lowBalanceReminderBatchSize).
			Find(&users).Error
		if err != nil {
			common.SysError(common.LogText("low balance reminder query failed: %s", err.Error()))
			return
		}
		if len(users) == 0 {
			break
		}
		lastId = users[len(users)-1].Id

		for i := range users {
			if err := sendLowBalanceReminderEmail(&users[i], todayStart, now); err != nil {
				failed++
				common.SysError(common.LogText("low balance reminder to user %d failed: %s", users[i].Id, err.Error()))
				continue
			}
			sent++
		}
		if len(users) < lowBalanceReminderBatchSize {
			break
		}
	}

	if sent > 0 || failed > 0 {
		common.SysLog(common.LogText("low balance reminder finished: sent=%d failed=%d", sent, failed))
	}
}

func sendLowBalanceReminderEmail(user *model.User, todayStart time.Time, now time.Time) error {
	if user.LowBalanceReminderThreshold <= 0 {
		return nil
	}
	if user.LowBalanceReminderLastSentAt >= todayStart.Unix() {
		return nil
	}

	setting := user.GetSetting()
	receiver := strings.TrimSpace(setting.NotificationEmail)
	if receiver == "" {
		receiver = strings.TrimSpace(user.Email)
	}
	if receiver == "" {
		return nil
	}

	thresholdYuan := float64(user.LowBalanceReminderThreshold) / common.QuotaPerUnit
	balanceYuan := float64(user.Quota) / common.QuotaPerUnit
	if math.IsNaN(balanceYuan) || math.IsInf(balanceYuan, 0) {
		balanceYuan = 0
	}

	displayName := user.DisplayName
	if displayName == "" {
		displayName = user.Username
	}
	topupURL := strings.TrimRight(system_setting.ServerAddress, "/") + "/wallet"
	content := fmt.Sprintf(`<div style="max-width:560px;margin:0 auto;padding:24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif;color:#1f2937;">
  <h2 style="margin:0 0 16px;font-size:20px;color:#111827;">余额不足提醒</h2>
  <p style="margin:0 0 12px;line-height:1.7;">%s，您好：</p>
  <p style="margin:0 0 12px;line-height:1.7;">您的账户余额为 <strong style="color:#dc2626;">¥%.2f</strong>，已低于设定的提醒阈值 <strong>¥%.2f</strong>。</p>
  <p style="margin:0 0 12px;line-height:1.7;">为避免影响 API 调用，请及时充值。</p>
  <p style="margin:24px 0;"><a href="%s" style="display:inline-block;padding:10px 18px;border-radius:6px;background:#2563eb;color:#ffffff;text-decoration:none;">前往充值</a></p>
  <p style="margin:0;color:#6b7280;font-size:12px;line-height:1.6;">本邮件由 %s 自动发送，同一账户每天最多提醒一次。</p>
</div>`, html.EscapeString(displayName), balanceYuan, thresholdYuan, html.EscapeString(topupURL), html.EscapeString(common.SystemName))

	subject := fmt.Sprintf("%s 余额不足提醒", common.SystemName)
	if err := lowBalanceReminderSendEmail(subject, receiver, content); err != nil {
		return err
	}

	// 只在成功发送后写入时间戳；并发/重复运行时用条件更新兜底，保证同一天只成功提醒一次。
	result := model.DB.Model(&model.User{}).
		Where("id = ? AND low_balance_reminder_last_sent_at < ?", user.Id, todayStart.Unix()).
		Update("low_balance_reminder_last_sent_at", now.Unix())
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		common.SysLog(common.LogText("low balance reminder for user %d already sent today", user.Id))
	}
	return nil
}
