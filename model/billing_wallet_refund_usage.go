package model

import (
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only the fixed native measured-wallet refund body calls this helper, after
// the original wallet and Key checks. Its usage is a nonnegative actual charge
// and one completed request. General/task callers retain ApplyTaskUsageDeltaTx.
// The successful UPDATEs check current counters atomically; a zero-row result
// must be explained by a fresh locked read, never treated as acknowledged usage.
func applyMeasuredWalletRefundUsageTx(tx *gorm.DB, userID, channelID, actual int) error {
	if tx != nil && tx.Statement != nil && tx.Statement.Context != nil {
		if err := tx.Statement.Context.Err(); err != nil {
			return err
		}
	}
	if _, err := billingAccountAdmissionNativeTx(tx); err != nil {
		return err
	}
	if userID <= 0 || actual < 0 || actual > common.MaxQuota {
		return errors.New("invalid measured wallet accounting adjustment")
	}
	var updatedUser User
	result := tx.Model(&updatedUser).
		Clauses(clause.Returning{Columns: []clause.Column{{Name: "id"}}}).
		Where("id = ? AND used_quota <= ? AND request_count < ?", userID, math.MaxInt-actual, math.MaxInt32).
		Updates(map[string]any{
			"used_quota":    gorm.Expr("used_quota + ?", actual),
			"request_count": gorm.Expr("request_count + ?", 1),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var current struct {
			ID           int
			UsedQuota    sql.NullInt64
			RequestCount sql.NullInt64
		}
		// Model(User) keeps the original soft-delete query scope even though
		// nullable destinations are needed to distinguish corrupt NULL values.
		if err := lockForUpdate(tx).Model(&User{}).Select("id", "used_quota", "request_count").
			Where("id = ?", userID).Take(&current).Error; err != nil {
			return err
		}
		if !current.UsedQuota.Valid || !current.RequestCount.Valid {
			return errors.New("invalid task user accounting counters")
		}
		if current.UsedQuota.Int64 > int64(math.MaxInt-actual) || current.RequestCount.Int64 >= math.MaxInt32 {
			return errors.New("task user accounting adjustment would overflow")
		}
		return errors.New("task user accounting update affected 0 rows")
	}
	if result.RowsAffected != 1 || updatedUser.Id != userID {
		return fmt.Errorf("task user accounting update affected %d rows or returned a different identity", result.RowsAffected)
	}
	if channelID <= 0 || actual == 0 {
		return nil
	}
	var updatedChannel Channel
	result = tx.Model(&updatedChannel).
		Clauses(clause.Returning{Columns: []clause.Column{{Name: "id"}}}).
		Where("id = ? AND used_quota <= ?", channelID, math.MaxInt64-int64(actual)).
		Update("used_quota", gorm.Expr("used_quota + ?", actual))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var current struct {
			ID        int
			UsedQuota sql.NullInt64
		}
		err := lockForUpdate(tx).Model(&Channel{}).Select("id", "used_quota").
			Where("id = ?", channelID).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // The original contract has no counter for a deleted channel.
		}
		if err != nil {
			return err
		}
		if !current.UsedQuota.Valid {
			return errors.New("invalid task channel accounting counter")
		}
		if current.UsedQuota.Int64 > math.MaxInt64-int64(actual) {
			return errors.New("task channel accounting adjustment would overflow")
		}
		return errors.New("task channel accounting update affected 0 rows")
	}
	if result.RowsAffected != 1 || updatedChannel.Id != channelID {
		return fmt.Errorf("task channel accounting update affected %d rows or returned a different identity", result.RowsAffected)
	}
	return nil
}
