package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type measuredUsageCounters struct {
	ID           int
	UsedQuota    sql.NullInt64
	RequestCount sql.NullInt64
	DeletedAt    gorm.DeletedAt
}

type measuredUsageState struct {
	Users    []measuredUsageCounters
	Channels []measuredUsageCounters
}

func measuredUsageReadback(t *testing.T, userID, channelID int) measuredUsageState {
	t.Helper()
	var result measuredUsageState
	require.NoError(t, DB.Unscoped().Model(&User{}).Select("id", "used_quota", "request_count", "deleted_at").
		Where("id = ?", userID).Find(&result.Users).Error)
	require.NoError(t, DB.Model(&Channel{}).Select("id", "used_quota").
		Where("id = ?", channelID).Find(&result.Channels).Error)
	return result
}

func TestMeasuredWalletRefundUsageBoundsPostgres(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		user, count, channel int64
		actual               int
		wantError            string
	}{
		{name: "ordinary", user: 10, count: 2, channel: 20, actual: 7},
		{name: "zero_actual_counts_request", user: math.MaxInt64, channel: math.MaxInt64},
		{name: "exact_upper_bounds", user: math.MaxInt64 - 1, count: math.MaxInt32 - 1, channel: math.MaxInt64 - 1, actual: 1},
		{name: "negative_counters_remain_valid", user: -5, count: -2, channel: -7, actual: 2},
		{name: "signed_lower_bounds", user: math.MinInt64, count: math.MinInt32, channel: math.MinInt64, actual: 1},
		{name: "user_overflow", user: math.MaxInt64, actual: 1, wantError: "task user accounting adjustment would overflow"},
		{name: "channel_overflow", channel: math.MaxInt64, actual: 1, wantError: "task channel accounting adjustment would overflow"},
		{name: "request_count_overflow_even_for_zero_actual", count: math.MaxInt32, wantError: "task user accounting adjustment would overflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).
				Updates(map[string]any{"used_quota": tc.user, "request_count": tc.count}).Error)
			require.NoError(t, DB.Model(&Channel{}).Where("id = ?", f.recovery.ChannelID).Update("used_quota", tc.channel).Error)
			before := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
			err := DB.Transaction(func(tx *gorm.DB) error {
				return applyMeasuredWalletRefundUsageTx(tx, f.owner.UserID, f.recovery.ChannelID, tc.actual)
			})
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				assert.Equal(t, before, measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID))
				return
			}
			require.NoError(t, err)
			after := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
			require.Len(t, after.Users, 1)
			require.Len(t, after.Channels, 1)
			assert.Equal(t, sql.NullInt64{Int64: tc.user + int64(tc.actual), Valid: true}, after.Users[0].UsedQuota)
			assert.Equal(t, sql.NullInt64{Int64: tc.count + 1, Valid: true}, after.Users[0].RequestCount)
			assert.Equal(t, sql.NullInt64{Int64: tc.channel + int64(tc.actual), Valid: true}, after.Channels[0].UsedQuota)
		})
	}
}

func TestMeasuredWalletRefundUsageMissingAndNullPostgres(t *testing.T) {
	for _, mode := range []string{"user_missing", "user_soft_deleted", "channel_missing", "channel_zero", "user_usage_null", "user_count_null", "channel_null", "zero_actual_channel_null"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			userID, channelID, actual := f.owner.UserID, f.recovery.ChannelID, 7
			switch mode {
			case "user_missing":
				require.NoError(t, DB.Unscoped().Delete(&User{}, userID).Error)
			case "user_soft_deleted":
				require.NoError(t, DB.Delete(&User{}, userID).Error)
			case "channel_missing":
				require.NoError(t, DB.Delete(&Channel{}, channelID).Error)
			case "channel_zero":
				channelID = 0
			case "user_usage_null":
				require.NoError(t, DB.Exec("UPDATE users SET used_quota = NULL WHERE id = ?", userID).Error)
			case "user_count_null":
				require.NoError(t, DB.Exec("UPDATE users SET request_count = NULL WHERE id = ?", userID).Error)
			case "channel_null", "zero_actual_channel_null":
				require.NoError(t, DB.Exec("UPDATE channels SET used_quota = NULL WHERE id = ?", channelID).Error)
				if mode == "zero_actual_channel_null" {
					actual = 0
				}
			}
			before := measuredUsageReadback(t, userID, f.recovery.ChannelID)
			err := DB.Transaction(func(tx *gorm.DB) error {
				return applyMeasuredWalletRefundUsageTx(tx, userID, channelID, actual)
			})
			after := measuredUsageReadback(t, userID, f.recovery.ChannelID)
			switch mode {
			case "user_missing", "user_soft_deleted":
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				assert.Equal(t, before, after)
			case "user_usage_null", "user_count_null", "channel_null":
				require.ErrorContains(t, err, "accounting counter")
				assert.Equal(t, before, after, "NULL is not an acknowledged zero counter")
			default:
				require.NoError(t, err)
				require.Len(t, after.Users, 1)
				assert.EqualValues(t, actual, after.Users[0].UsedQuota.Int64)
				assert.EqualValues(t, 1, after.Users[0].RequestCount.Int64)
				assert.Equal(t, before.Channels, after.Channels, "missing/unused channel has no counter mutation")
			}
		})
	}
}

func TestMeasuredWalletRefundUsageUnexplainedZeroPostgres(t *testing.T) {
	for _, table := range []string{"users", "channels"} {
		t.Run(table, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			id := f.owner.UserID
			if table == "channels" {
				id = f.recovery.ChannelID
			}
			// Real PostgreSQL can suppress an UPDATE through a trigger. A zero
			// result with a present, in-range row must not report success.
			require.NoError(t, DB.Exec(fmt.Sprintf(`CREATE FUNCTION measured_usage_suppress_update() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.id = %d THEN RETURN NULL; END IF; RETURN NEW; END $$`, id)).Error)
			t.Cleanup(func() { require.NoError(t, DB.Exec("DROP FUNCTION measured_usage_suppress_update() CASCADE").Error) })
			require.NoError(t, DB.Exec("CREATE TRIGGER measured_usage_suppress BEFORE UPDATE ON "+table+" FOR EACH ROW EXECUTE FUNCTION measured_usage_suppress_update()").Error)
			before := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
			err := DB.Transaction(func(tx *gorm.DB) error {
				return applyMeasuredWalletRefundUsageTx(tx, f.owner.UserID, f.recovery.ChannelID, 7)
			})
			require.ErrorContains(t, err, "accounting update affected 0 rows")
			assert.Equal(t, before, measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID))
		})
	}
}

func TestMeasuredWalletRefundUsageConcurrentPostgres(t *testing.T) {
	for _, mode := range []string{"same_user", "different_users_same_channel", "same_channel_bound"} {
		t.Run(mode, func(t *testing.T) {
			first := measuredRefundPostgresFixture(t, false)
			owners := []int{first.owner.UserID, first.owner.UserID}
			if mode != "same_user" {
				second := measuredRefundPostgresFixture(t, false)
				owners[1] = second.owner.UserID
			}
			channelID := first.recovery.ChannelID
			if mode == "same_channel_bound" {
				require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channelID).Update("used_quota", int64(math.MaxInt64-5)).Error)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			blocker := DB.WithContext(ctx).Begin()
			require.NoError(t, blocker.Error)
			var wg sync.WaitGroup
			t.Cleanup(func() {
				cancel()
				_ = blocker.Rollback().Error
				wg.Wait()
			})
			if mode == "same_user" {
				var user User
				require.NoError(t, lockForUpdate(blocker).First(&user, owners[0]).Error)
			} else {
				var channel Channel
				require.NoError(t, lockForUpdate(blocker).First(&channel, channelID).Error)
			}
			pids := make(chan int, 2)
			results := make(chan error, 2)
			for _, userID := range owners {
				wg.Go(func() {
					results <- DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
						var pid int
						if err := tx.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
							return err
						}
						pids <- pid
						return applyMeasuredWalletRefundUsageTx(tx, userID, channelID, 3)
					})
				})
			}
			var waiting []int
			for range 2 {
				select {
				case pid := <-pids:
					waiting = append(waiting, pid)
				case <-ctx.Done():
					require.NoError(t, ctx.Err())
				}
			}
			require.Eventually(t, func() bool {
				var count int64
				if err := DB.Raw("SELECT count(*) FROM pg_stat_activity WHERE pid IN ? AND wait_event_type = 'Lock'", waiting).Scan(&count).Error; err != nil {
					return false
				}
				return count == 2
			}, 2*time.Second, 10*time.Millisecond, "both real PG writers must wait on the held financial row")
			require.NoError(t, blocker.Commit().Error)
			wg.Wait()
			close(results)
			success, overflow := 0, 0
			for err := range results {
				if err == nil {
					success++
				} else {
					require.ErrorContains(t, err, "task channel accounting adjustment would overflow")
					overflow++
				}
			}
			if mode == "same_channel_bound" {
				assert.Equal(t, 1, success)
				assert.Equal(t, 1, overflow)
			} else {
				assert.Equal(t, 2, success)
				assert.Zero(t, overflow)
			}
			var channel Channel
			require.NoError(t, DB.First(&channel, channelID).Error)
			if mode == "same_channel_bound" {
				assert.EqualValues(t, math.MaxInt64-2, channel.UsedQuota)
			} else {
				assert.EqualValues(t, 6, channel.UsedQuota)
			}
			var users []User
			require.NoError(t, DB.Where("id IN ?", owners).Find(&users).Error)
			used, count := 0, 0
			for _, user := range users {
				used += user.UsedQuota
				count += user.RequestCount
			}
			assert.Equal(t, success*3, used)
			assert.Equal(t, success, count, "a rejected channel update rolls back its already-updated user")
		})
	}
}

func TestMeasuredWalletRefundUsageFailureRollsBackSettlementPostgres(t *testing.T) {
	for _, mode := range []string{"user_max", "count_max", "channel_max", "channel_null", "original_key_first"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			switch mode {
			case "user_max", "original_key_first":
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Update("used_quota", int64(math.MaxInt64)).Error)
				if mode == "original_key_first" {
					require.NoError(t, DB.Model(&Token{}).Where("id = ?", f.owner.TokenID).Update("key", "synthetic-changed-before-usage").Error)
				}
			case "count_max":
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Update("request_count", math.MaxInt32).Error)
			case "channel_max":
				require.NoError(t, DB.Model(&Channel{}).Where("id = ?", f.recovery.ChannelID).Update("used_quota", int64(math.MaxInt64)).Error)
			case "channel_null":
				require.NoError(t, DB.Exec("UPDATE channels SET used_quota = NULL WHERE id = ?", f.recovery.ChannelID).Error)
			}
			before := f.money(t)
			counters := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.Error(t, err)
			if mode == "original_key_first" {
				code, _ := BillingRefundErrorCode(err)
				assert.Equal(t, "identity_mismatch", code)
			}
			assert.Equal(t, BillingWalletRefundSettlement{}, result)
			assert.Equal(t, before, f.money(t), "wallet, Key, usage and projection share the same rollback")
			assert.Equal(t, counters, measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID))
			owner := f.storedOwner(t)
			assert.Equal(t, BillingSettlementReview, owner.State)
			assert.Equal(t, 70, owner.ActualQuota)
		})
	}
}

type measuredUsageWrappedTx struct{ *sql.Tx }

func TestMeasuredWalletRefundUsageScopePostgres(t *testing.T) {
	t.Run("generic_path_retains_its_transaction_contract", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
			native, err := billingAccountAdmissionNativeTx(tx)
			if err != nil {
				return err
			}
			wrapped := tx.Session(&gorm.Session{NewDB: true, Context: tx.Statement.Context})
			wrapped.Statement.ConnPool = &measuredUsageWrappedTx{Tx: native}
			if err := applyMeasuredWalletRefundUsageTx(wrapped, f.owner.UserID, f.recovery.ChannelID, 7); !errors.Is(err, errBillingAccountAdmissionUnqualified) {
				return fmt.Errorf("unexpected native-only helper result for a wrapped transaction: %v", err)
			}
			return ApplyTaskUsageDeltaTx(wrapped, f.owner.UserID, f.recovery.ChannelID, 7, 1)
		}))
		state := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
		assert.EqualValues(t, 7, state.Users[0].UsedQuota.Int64)
		assert.EqualValues(t, 1, state.Users[0].RequestCount.Int64)
		assert.EqualValues(t, 7, state.Channels[0].UsedQuota.Int64)
	})
	t.Run("cancellation_preserves_context_error", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
		err := DB.Transaction(func(tx *gorm.DB) error {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return applyMeasuredWalletRefundUsageTx(tx.WithContext(ctx), f.owner.UserID, f.recovery.ChannelID, 7)
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, before, measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID))
	})
	t.Run("invalid_actual_is_rejected_before_writing", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID)
		for _, actual := range []int{-1, common.MaxQuota + 1} {
			err := DB.Transaction(func(tx *gorm.DB) error {
				return applyMeasuredWalletRefundUsageTx(tx, f.owner.UserID, f.recovery.ChannelID, actual)
			})
			require.Error(t, err)
			assert.Equal(t, before, measuredUsageReadback(t, f.owner.UserID, f.recovery.ChannelID))
		}
	})
}
