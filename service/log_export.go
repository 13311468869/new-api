package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const logExportLockTTL = time.Minute

const logExportLockRenewScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return 0`

const logExportLockReleaseScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`

// logExportLocks holds the running exports when Redis is disabled.
var logExportLocks sync.Map

// AcquireLogExportLock reserves the one log export a user may run at a time.
// With Redis the reservation spans all nodes and lapses within a minute if
// this node dies. ok is false while another export of the user is running;
// otherwise release must be called when the export ends.
func AcquireLogExportLock(userId int) (release func(), ok bool, err error) {
	if !common.RedisEnabled {
		if _, running := logExportLocks.LoadOrStore(userId, struct{}{}); running {
			return nil, false, nil
		}
		return func() { logExportLocks.Delete(userId) }, true, nil
	}

	ctx := context.Background()
	key := fmt.Sprintf("log_export:%d", userId)
	owner := common.GetRandomString(16)
	acquired, err := common.RDB.SetNX(ctx, key, owner, logExportLockTTL).Result()
	if err != nil || !acquired {
		return nil, false, err
	}

	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(logExportLockTTL / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				common.RDB.Eval(ctx, logExportLockRenewScript, []string{key}, owner, logExportLockTTL.Milliseconds())
			}
		}
	}()
	return func() {
		close(stop)
		common.RDB.Eval(ctx, logExportLockReleaseScript, []string{key}, owner)
	}, true, nil
}

// logExportRates 在未启用 Redis 时充当导出频率限制的本地存储。
type logExportRateEntry struct {
	windowStart time.Time
	count       int
	lastAt      time.Time
}

var (
	logExportRateMu sync.Mutex
	logExportRates  = map[int]*logExportRateEntry{}
)

// ReserveLogExportSlot 限制单个用户的导出频率：两次之间至少间隔 5 分钟，
// 每小时最多 3 次。Redis 跨节点共享计数；未启用 Redis 时退化为进程内计数。
// 频率限制属于保护性措施，Redis 异常时放行，不因为限流组件故障而挡住导出。
func ReserveLogExportSlot(userId int) error {
	if userId <= 0 {
		return nil
	}
	if common.RedisEnabled {
		ctx := context.Background()
		cdKey := fmt.Sprintf("log_export_cd:%d", userId)
		acquired, err := common.RDB.SetNX(ctx, cdKey, 1, logExportCooldown).Result()
		if err != nil {
			return nil
		}
		if !acquired {
			return ErrLogExportCooldown
		}
		cntKey := fmt.Sprintf("log_export_cnt:%d", userId)
		n, err := common.RDB.Incr(ctx, cntKey).Result()
		if err != nil {
			return nil
		}
		if n == 1 {
			common.RDB.Expire(ctx, cntKey, time.Hour)
		}
		if n > logExportHourlyLimit {
			return ErrLogExportHourlyLimit
		}
		return nil
	}

	now := time.Now()
	logExportRateMu.Lock()
	defer logExportRateMu.Unlock()
	entry := logExportRates[userId]
	if entry == nil {
		entry = &logExportRateEntry{windowStart: now}
		logExportRates[userId] = entry
	}
	if !entry.lastAt.IsZero() && now.Sub(entry.lastAt) < logExportCooldown {
		return ErrLogExportCooldown
	}
	if now.Sub(entry.windowStart) >= time.Hour {
		entry.windowStart = now
		entry.count = 0
	}
	entry.count++
	entry.lastAt = now
	if entry.count > logExportHourlyLimit {
		return ErrLogExportHourlyLimit
	}
	return nil
}

// ResetLogExportRateLimiter 清空进程内的导出频率计数，仅用于测试隔离
// （生产多节点共享 Redis 计数，单节点重启时冷却窗口重新开始是可接受的）。
func ResetLogExportRateLimiter() {
	logExportRateMu.Lock()
	defer logExportRateMu.Unlock()
	logExportRates = map[int]*logExportRateEntry{}
}
