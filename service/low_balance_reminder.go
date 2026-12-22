package service

import (
	"errors"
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
	"gorm.io/gorm"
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

// StartLowBalanceReminderTask 每天检查一次被推荐人的余额：低于各自阈值时给被推荐人及其推荐人发提醒邮件。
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
			Select("id", "username", "display_name", "email", "quota", "setting", "inviter_id", "low_balance_reminder_threshold", "low_balance_reminder_last_sent_at").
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

func lowBalanceReminderReceiver(user *model.User) string {
	setting := user.GetSetting()
	receiver := strings.TrimSpace(setting.NotificationEmail)
	if receiver == "" {
		receiver = strings.TrimSpace(user.Email)
	}
	return receiver
}

func sendLowBalanceReminderEmail(user *model.User, todayStart time.Time, now time.Time) error {
	if user.LowBalanceReminderThreshold <= 0 {
		return nil
	}
	if user.LowBalanceReminderLastSentAt >= todayStart.Unix() {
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
	serverAddress := strings.TrimRight(system_setting.ServerAddress, "/")

	attempted := 0
	succeeded := 0
	var lastErr error

	receiver := lowBalanceReminderReceiver(user)
	if receiver != "" {
		attempted++
		topupURL := serverAddress + "/wallet"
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
			lastErr = err
		} else {
			succeeded++
		}
	}

	// 推荐人邮件：告知其推荐的客户余额不足，避免客户停服后才发现。
	if user.InviterId > 0 && user.InviterId != user.Id {
		var inviter model.User
		err := model.DB.
			Select("id", "username", "display_name", "email", "setting", "status").
			First(&inviter, user.InviterId).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysLog(common.LogText("low balance reminder inviter %d not found for user %d", user.InviterId, user.Id))
		} else if err != nil {
			lastErr = err
			common.SysError(common.LogText("low balance reminder load inviter %d failed: %s", user.InviterId, err.Error()))
		} else if inviter.Status == common.UserStatusEnabled {
			inviterReceiver := lowBalanceReminderReceiver(&inviter)
			if inviterReceiver != "" && inviterReceiver != receiver {
				attempted++
				customerURL := serverAddress + "/my-customers"
				customerName := displayName
				if user.Username != "" && user.Username != displayName {
					customerName = fmt.Sprintf("%s（@%s）", displayName, user.Username)
				}
				content := fmt.Sprintf(`<div style="max-width:560px;margin:0 auto;padding:24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif;color:#1f2937;">
  <h2 style="margin:0 0 16px;font-size:20px;color:#111827;">推荐客户余额不足提醒</h2>
  <p style="margin:0 0 12px;line-height:1.7;">您好：</p>
  <p style="margin:0 0 12px;line-height:1.7;">您推荐的客户 <strong>%s</strong> 当前余额为 <strong style="color:#dc2626;">¥%.2f</strong>，已低于设定的提醒阈值 <strong>¥%.2f</strong>。</p>
  <p style="margin:0 0 12px;line-height:1.7;">客户余额不足可能影响其后续 API 调用，建议及时联系客户充值。</p>
  <p style="margin:24px 0;"><a href="%s" style="display:inline-block;padding:10px 18px;border-radius:6px;background:#2563eb;color:#ffffff;text-decoration:none;">查看我的客户</a></p>
  <p style="margin:0;color:#6b7280;font-size:12px;line-height:1.6;">本邮件由 %s 自动发送，同一客户每天最多提醒一次。</p>
</div>`, html.EscapeString(customerName), balanceYuan, thresholdYuan, html.EscapeString(customerURL), html.EscapeString(common.SystemName))
				subject := fmt.Sprintf("%s 推荐客户余额不足提醒", common.SystemName)
				if err := lowBalanceReminderSendEmail(subject, inviterReceiver, content); err != nil {
					lastErr = err
					common.SysError(common.LogText("low balance reminder to inviter %d for user %d failed: %s", inviter.Id, user.Id, err.Error()))
				} else {
					succeeded++
				}
			}
		}
	}

	// 至少成功发送一封才写时间戳，避免 SMTP 故障时当天不再重试；
	// 只要有一封成功也写，避免另一封失败导致同一收件人当天收到重复提醒。
	if attempted == 0 {
		return nil
	}
	if succeeded == 0 {
		return lastErr
	}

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
