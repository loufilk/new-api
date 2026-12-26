package model

import (
	"context"
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DayStart identifies the original reservation's Beijing day, not the
// completion time. The next day needs no reset job or distributed timer.
type TokenDailyUsage struct {
	TokenID  int   `gorm:"primaryKey;autoIncrement:false"`
	DayStart int64 `gorm:"primaryKey;autoIncrement:false"`
	Used     int64 `gorm:"not null"`
}

// Active speed reservations for capped keys survive Redis loss and worker
// restarts. The worker removes a hold in the receipt transaction. No secret
// or payload is stored here.
type TokenDailyHold struct {
	RequestID string `gorm:"primaryKey;size:64"`
	TokenID   int    `gorm:"not null;index"`
	UserID    int    `gorm:"not null"`
	DayStart  int64  `gorm:"not null"`
	Amount    int    `gorm:"not null"`
}

var ErrTokenDailyQuota = errors.New("Daily API key quota exceeded")

func TokenQuotaDay(at int64) int64 {
	const offset = 8 * 3600
	return (at+offset)/86400*86400 - offset
}

func LoadTokenDailyUsage(ctx context.Context, tokens []*Token, now int64) error {
	day := TokenQuotaDay(now)
	byID := make(map[int]*Token)
	var ids []int
	for _, token := range tokens {
		if token == nil || token.DailyQuota <= 0 {
			continue
		}
		token.DailyUsedQuota = 0
		token.DailyResetAt = day + 86400
		byID[token.Id] = token
		ids = append(ids, token.Id)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []TokenDailyUsage
	if err := DB.WithContext(ctx).Where("token_id IN ? AND day_start = ?", ids, day).Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		if t := byID[r.TokenID]; t != nil {
			t.DailyUsedQuota = r.Used
		}
	}
	return nil
}

// The caller owns the token row lock, which serializes both the first
// bucket insert and any concurrent changes to the daily limit. The final
// cost is accountable even when larger than the estimate. Only a new
// reservation may be refused for insufficient quota.
func changeDailyUsageTx(tx *gorm.DB, token Token, day int64, amount int64, reserve bool) error {
	if token.DailyQuota == 0 && token.DailyTrackedSince == 0 {
		return nil
	}
	if day <= 0 || day != TokenQuotaDay(day) {
		return errors.New("invalid token quota day")
	}
	var usage TokenDailyUsage
	db := tx.Session(&gorm.Session{NewDB: true})
	result := db.Where("token_id = ? AND day_start = ?", token.Id, day).Limit(1).Find(&usage)
	if result.Error != nil {
		return result.Error
	}
	if usage.Used < 0 || amount > math.MaxInt64-usage.Used {
		return errors.New("invalid daily token counter")
	}
	if reserve && token.DailyQuota > 0 && (usage.Used >= int64(token.DailyQuota) || amount > int64(token.DailyQuota)-usage.Used) {
		return ErrTokenDailyQuota
	}
	if amount == 0 {
		return nil
	}
	// A refund from before the limit was first enabled has no reservation
	// in the new counter. It must never mint negative usage.
	usage.TokenID, usage.DayStart = token.Id, day
	usage.Used = max(0, usage.Used+amount)
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "token_id"}, {Name: "day_start"}}, DoUpdates: clause.AssignmentColumns([]string{"used"})}).Create(&usage).Error
}

// ReserveSpeedDailyQuota holds only the increase on a retry. Check all
// outstanding days for a finite lifetime quota, including a stream still
// running from yesterday. The ordinary speed queue remains the money owner.
func ReserveSpeedDailyQuota(ctx context.Context, event SpeedBillingEvent, key string, target int) error {
	if event.TokenID <= 0 || event.RequestID == "" || event.UserID <= 0 || target < 0 || target > common.MaxQuota || event.DailyDay != TokenQuotaDay(event.CreatedAt) {
		return ErrTokenInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var token Token
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", event.TokenID, event.UserID).First(&token).Error; err != nil {
			return err
		}
		if key == "" || token.Key != key || token.Status != common.TokenStatusEnabled || token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp() {
			return ErrTokenInvalid
		}
		var hold TokenDailyHold
		result := tx.Where("request_id = ?", event.RequestID).Limit(1).Find(&hold)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			if hold.TokenID != token.Id || hold.UserID != token.UserId || hold.DayStart != event.DailyDay {
				return ErrTokenInvalid
			}
			if target <= hold.Amount {
				return nil
			}
		} else {
			var completed int64
			if err := tx.Model(&SpeedBillingReceipt{}).Where("event_id = ?", event.EventID).Count(&completed).Error; err != nil {
				return err
			}
			if completed > 0 {
				return ErrBillingFinalized
			}
			hold = TokenDailyHold{RequestID: event.RequestID, UserID: token.UserId, TokenID: token.Id, DayStart: event.DailyDay}
		}
		increase := target - hold.Amount
		if !token.UnlimitedQuota {
			var held int64
			if err := tx.Model(&TokenDailyHold{}).Select("COALESCE(SUM(amount),0)").Where("token_id = ?", token.Id).Scan(&held).Error; err != nil {
				return err
			}
			if held < 0 || held >= int64(token.RemainQuota) || int64(increase) > int64(token.RemainQuota)-held {
				return ErrSpeedBillingInsufficientToken
			}
		}
		if err := changeDailyUsageTx(tx, token, event.DailyDay, int64(increase), true); err != nil {
			return err
		}
		hold.Amount = target
		if result.RowsAffected > 0 {
			return tx.Model(&hold).Update("amount", target).Error
		}
		return tx.Create(&hold).Error
	})
}

// finishSpeedDailyTx executes only for a new receipt, or a confirmed
// cancellation. Task adjustments use the original day and have no new hold.
func finishSpeedDailyTx(tx *gorm.DB, event SpeedBillingEvent, refund bool) error {
	var token Token
	err := lockForUpdate(tx.Unscoped()).Where("id = ? AND user_id = ?", event.TokenID, event.UserID).First(&token).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	amount := int64(event.Quota)
	if !event.Adjustment {
		var hold TokenDailyHold
		res := tx.Where("request_id = ?", event.RequestID).Limit(1).Find(&hold)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 && refund {
			return nil
		}
		if res.RowsAffected == 0 || hold.TokenID != event.TokenID || hold.UserID != event.UserID || hold.DayStart != event.DailyDay {
			return errors.New("missing or inconsistent daily token hold")
		}
		amount -= int64(hold.Amount)
		if err := tx.Delete(&hold).Error; err != nil {
			return err
		}
	}
	if token.Id == 0 {
		return nil
	}
	return changeDailyUsageTx(tx, token, event.DailyDay, amount, false)
}

func ReleaseSpeedDailyQuota(ctx context.Context, event SpeedBillingEvent) error {
	if event.DailyDay == 0 || event.Adjustment {
		return nil
	}
	event.Quota = 0
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return finishSpeedDailyTx(tx, event, true) })
}

func applyDailyBillingDeltaTx(tx *gorm.DB, token Token, createdAt int64, delta int) error {
	if token.DailyQuota == 0 && token.DailyTrackedSince == 0 || delta == 0 || createdAt <= 0 || createdAt < token.DailyTrackedSince {
		return nil
	}
	return changeDailyUsageTx(tx, token, TokenQuotaDay(createdAt), -int64(delta), false)
}
