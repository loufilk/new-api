package model

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const quotaReminderMarkTTL = 30 * 24 * time.Hour

// quotaReminderMarks stores per-user low-balance reminder marks when Redis is
// disabled.
var quotaReminderMarks sync.Map

func quotaReminderKey(userId int) string {
	return fmt.Sprintf("quota_reminded:%d", userId)
}

// Strict reservations debit users.quota before they become settled spending.
// Their versioned owners and wallet mutations commit together, so add back
// only still-open wallet holds. One statement keeps both reads on the same
// snapshot while another request settles or refunds. Redis admission estimates
// never enter this balance, and terminal owners no longer contribute a hold.
func GetSettledUserQuota(userId int) (int, error) {
	holds := DB.Model(&BillingFinalization{}).Select("COALESCE(SUM(source_held), 0)").
		Where("user_id = ? AND source = ? AND state IN ?", userId, "wallet", []string{
			BillingHeld, BillingDeliveryUnknown, BillingSettlementReview, BillingRefundReady, BillingRefundReview,
		})
	var account User
	err := DB.Select("quota + (?) AS quota", holds).First(&account, userId).Error
	return account.Quota, err
}

// ClaimWalletQuotaReminder updates the low-balance reminder latch for userId.
// While below is true, only the first call of a drop returns true; calls with
// below false clear the latch so the next drop reminds again. With Redis, all
// nodes share the latch.
func ClaimWalletQuotaReminder(userId int, below bool) (bool, error) {
	if !below {
		return false, ClearWalletQuotaReminder(userId)
	}
	if !common.RedisEnabled || common.RDB == nil {
		_, reminded := quotaReminderMarks.LoadOrStore(userId, struct{}{})
		return !reminded, nil
	}
	return common.RDB.SetNX(context.Background(), quotaReminderKey(userId), 1, quotaReminderMarkTTL).Result()
}

// ClearWalletQuotaReminder clears the low-balance reminder latch for userId.
func ClearWalletQuotaReminder(userId int) error {
	if !common.RedisEnabled || common.RDB == nil {
		quotaReminderMarks.Delete(userId)
		return nil
	}
	return common.RDB.Del(context.Background(), quotaReminderKey(userId)).Err()
}

// rearmWalletQuotaReminderIfRecovered clears a user's reminder latch after a
// credit lifts the wallet balance back to or above the reminder threshold.
// Credits that keep the balance below the threshold leave the latch in place.
func rearmWalletQuotaReminderIfRecovered(userId int) {
	if userId <= 0 {
		return
	}
	if !common.RedisEnabled || common.RDB == nil {
		if _, marked := quotaReminderMarks.Load(userId); !marked {
			return
		}
	} else {
		exists, err := common.RDB.Exists(context.Background(), quotaReminderKey(userId)).Result()
		if err != nil || exists == 0 {
			return
		}
	}
	balance, err := GetSettledUserQuota(userId)
	if err != nil {
		return
	}
	threshold := float64(common.QuotaRemindThreshold)
	if setting, settingErr := GetUserSetting(userId, true); settingErr == nil && setting.QuotaWarningThreshold != 0 {
		threshold = setting.QuotaWarningThreshold
	}
	if float64(balance) >= threshold {
		if err := ClearWalletQuotaReminder(userId); err != nil {
			common.SysLog(common.LogText("failed to clear the quota reminder mark of user %d: %s", userId, err.Error()))
		}
	}
}

// OnSpeedWalletSettlement is installed at startup by the notification service.
// The post-commit callback sees the serialized spendable before/after pair,
// which may include retained strict holds during a hot mode handover. Duplicate
// events, failed transactions and subscription charges do not trigger it.
var OnSpeedWalletSettlement func(user User, before int64)
