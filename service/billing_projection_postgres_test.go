package service

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingShadowProjectionPostgres(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable TEST_SERVICE_POSTGRES_DSN")
	}
	pool, err := model.DB.DB()
	require.NoError(t, err)
	oldLimit := pool.Stats().MaxOpenConnections
	pool.SetMaxOpenConns(8)
	t.Cleanup(func() { pool.SetMaxOpenConns(oldLimit) })

	reset := func(t *testing.T) {
		t.Helper()
		for _, table := range []string{"billing_projection_events", "billing_projection_applied", "billing_projection_buckets"} {
			require.NoError(t, model.DB.Exec("DELETE FROM "+table).Error)
		}
	}
	assertQuota := func(t *testing.T, expected int) {
		t.Helper()
		assertUserBalances(t, 31201, 0, expected, 0)
		var token model.Token
		require.NoError(t, model.DB.First(&token, 31202).Error)
		require.Equal(t, expected, token.RemainQuota)
	}
	status := func(t *testing.T, pending, delivered int64) {
		t.Helper()
		s, err := model.InspectBillingProjection(t.Context(), model.DB)
		require.NoError(t, err)
		require.Equal(t, pending, s.Pending)
		require.Equal(t, delivered, s.Delivered)
	}

	t.Run("additive_upgrade_twice_preserves_history", func(t *testing.T) {
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "false")
		s := currentRefundSession(t, "shadow-existing", 100)
		require.NoError(t, s.Settle(60))
		assertQuota(t, 940)
		before := lifecycleOwner(t, s.relayInfo.RequestId)
		require.NoError(t, model.MigrateBillingProjection(t.Context(), model.DB))
		require.NoError(t, model.MigrateBillingProjection(t.Context(), model.DB))
		require.Equal(t, before, lifecycleOwner(t, s.relayInfo.RequestId))
		assertQuota(t, 940)
		var count int64
		require.NoError(t, model.DB.Model(&model.BillingProjectionEvent{}).Where("request_id = ?", s.relayInfo.RequestId).Count(&count).Error)
		require.Zero(t, count, "migration must not manufacture historical events")
	})

	t.Run("atomic_event_and_worker_failure", func(t *testing.T) {
		reset(t)
		t.Cleanup(func() { reset(t) })
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
		s := currentRefundSession(t, "shadow-atomic", 100)
		const hook = "synthetic-shadow-creation-failure"
		installFault := func(table string) {
			t.Helper()
			require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
				if tx.Statement.Table == table {
					tx.AddError(errors.New("synthetic unavailable projection write"))
				}
			}))
		}
		remove := func() { require.NoError(t, model.DB.Callback().Create().Remove(hook)) }
		installFault("billing_projection_events")
		cleaned := false
		t.Cleanup(func() {
			if !cleaned {
				remove()
			}
		})
		err := s.Settle(180)
		remove()
		cleaned = true
		require.Error(t, err)
		assertQuota(t, 900)
		owner := lifecycleOwner(t, s.relayInfo.RequestId)
		require.Equal(t, model.BillingSettlementReview, owner.State)
		require.Equal(t, 180, owner.ActualQuota)
		status(t, 0, 0)
		require.NoError(t, s.Settle(180))
		require.NoError(t, s.Settle(180))
		assertQuota(t, 820)
		status(t, 1, 0)
		var event model.BillingProjectionEvent
		require.NoError(t, model.DB.First(&event, "request_id = ?", s.relayInfo.RequestId).Error)
		require.EqualValues(t, 180, event.ActualQuota)
		require.Equal(t, 31202, event.TokenID)

		installFault("billing_projection_buckets")
		cleaned = false
		n, err := model.ProjectBillingBatch(t.Context(), model.DB, 128)
		remove()
		cleaned = true
		require.Error(t, err)
		require.Zero(t, n)
		assertQuota(t, 820)
		status(t, 1, 0)
		var count int64
		require.NoError(t, model.DB.Model(&model.BillingProjectionApplied{}).Count(&count).Error)
		require.Zero(t, count, "failed projection must roll back the guard")
		n, err = model.ProjectBillingBatch(t.Context(), model.DB, 128)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		status(t, 0, 1)
		var bucket model.BillingProjectionBucket
		require.NoError(t, model.DB.First(&bucket).Error)
		require.EqualValues(t, event.SettledAt/900*900, bucket.BucketStart)
		require.EqualValues(t, 1, bucket.RequestCount)
		require.EqualValues(t, 180, bucket.TotalQuota)
		require.Error(t, s.Settle(181))
		assertQuota(t, 820)
	})

	t.Run("concurrent_cross_month_replay", func(t *testing.T) {
		reset(t)
		t.Cleanup(func() { reset(t) })
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
		reader := currentRefundSession(t, "shadow-cross-month", 100)
		require.NoError(t, reader.Settle(74))
		n, err := model.ProjectBillingBatch(t.Context(), model.DB, 128)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		var original model.BillingProjectionBucket
		require.NoError(t, model.DB.First(&original).Error)
		requestID := reader.relayInfo.RequestId
		nextMonth := time.Now().UTC().AddDate(0, 1, 0).Unix()
		require.NoError(t, model.DB.Model(&model.BillingProjectionEvent{}).Where("request_id = ?", requestID).
			Updates(map[string]any{"delivered_at": 0, "created_at": nextMonth}).Error)
		owner := lifecycleOwner(t, requestID)
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for range 8 {
			wg.Go(func() { _, err := model.ProjectBillingBatch(t.Context(), model.DB, 1); errs <- err })
			wg.Go(func() {
				_, err := model.SettleBillingFinalization(t.Context(), owner, 74, func(*gorm.DB) error { return errors.New("replay cannot reapply") })
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		status(t, 0, 1)
		assertQuota(t, 926)
		var buckets []model.BillingProjectionBucket
		require.NoError(t, model.DB.Find(&buckets).Error)
		require.Equal(t, []model.BillingProjectionBucket{original}, buckets)
		var count int64
		require.NoError(t, model.DB.Model(&model.BillingProjectionApplied{}).Count(&count).Error)
		require.EqualValues(t, 1, count)
		t.Log("eight producer replays + eight worker replays: wallet/key 926, one 74-quota shadow event and guard, original UTC bucket")
	})

	t.Run("unknown_not_settled", func(t *testing.T) {
		reset(t)
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
		s := currentRefundSession(t, "shadow-unknown", 100)
		PreserveUnknownBillingDelivery(s.relayInfo)
		require.Error(t, s.Settle(0))
		status(t, 0, 0)
	})

	t.Run("disabled_does_not_write", func(t *testing.T) {
		reset(t)
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "false")
		s := currentRefundSession(t, "shadow-disabled", 100)
		require.NoError(t, s.Settle(60))
		assertQuota(t, 940)
		status(t, 0, 0)
	})
}
