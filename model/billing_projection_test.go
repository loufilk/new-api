package model

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingProjectionConcurrentWorkers(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable TEST_MODEL_POSTGRES_DSN")
	}
	require.NoError(t, MigrateBillingProjection(t.Context(), DB))
	for _, table := range []string{"billing_projection_events", "billing_projection_applied", "billing_projection_buckets"} {
		require.NoError(t, DB.Exec("DELETE FROM "+table).Error)
	}
	const at int64 = 1764547501
	var events []BillingProjectionEvent
	for i := range 64 {
		e := BillingProjectionEvent{RequestID: fmt.Sprintf("shadow-worker-%03d", i), UserID: 97000 + i%2,
			TokenID: 98000 + i%3, Source: "wallet", ActualQuota: int64(i), SettledAt: at, CreatedAt: at, Version: 1}
		e.PayloadHash = billingProjectionHash(e)
		events = append(events, e)
	}
	require.NoError(t, DB.Create(&events).Error)
	var wg sync.WaitGroup
	result := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			for {
				n, err := ProjectBillingBatch(t.Context(), DB, 3)
				if err != nil || n == 0 {
					result <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(result)
	for err := range result {
		require.NoError(t, err)
	}
	stats, err := InspectBillingProjection(t.Context(), DB)
	require.NoError(t, err)
	require.Zero(t, stats.Pending)
	require.EqualValues(t, 64, stats.Delivered)
	var total struct{ Count, Quota int64 }
	require.NoError(t, DB.Model(&BillingProjectionBucket{}).Select("sum(request_count) count, sum(total_quota) quota").Scan(&total).Error)
	require.EqualValues(t, 64, total.Count)
	require.EqualValues(t, 2016, total.Quota)
	retry := DB.Model(&BillingProjectionEvent{}).Where("request_id = ?", events[0].RequestID)
	require.NoError(t, retry.Update("delivered_at", 0).Error)
	n, err := ProjectBillingBatch(t.Context(), DB, 128)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	var retried struct{ Count, Quota int64 }
	require.NoError(t, DB.Model(&BillingProjectionBucket{}).Select("sum(request_count) count, sum(total_quota) quota").Scan(&retried).Error)
	require.Equal(t, total, retried)

	e := BillingProjectionEvent{RequestID: "shadow-cancel-mid-transaction", UserID: 97000, Source: "wallet",
		ActualQuota: 12, SettledAt: at, CreatedAt: at, Version: 1}
	e.PayloadHash = billingProjectionHash(e)
	require.NoError(t, DB.Create(&e).Error)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const hook = "shadow-cancel-before-bucket"
	canceled := false
	require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "billing_projection_buckets" {
			canceled = true
			cancel()
		}
	}))
	n, err = ProjectBillingBatch(ctx, DB, 128)
	require.NoError(t, DB.Callback().Create().Remove(hook))
	require.True(t, canceled, "the cancellation hit after the guard was staged")
	require.Error(t, err)
	require.Zero(t, n)
	var count int64
	require.NoError(t, DB.Model(&BillingProjectionApplied{}).Where("request_id = ?", e.RequestID).Count(&count).Error)
	require.Zero(t, count)
	n, err = ProjectBillingBatch(t.Context(), DB, 128)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, retry.Updates(map[string]any{"delivered_at": 0, "actual_quota": 999}).Error)
	n, err = ProjectBillingBatch(t.Context(), DB, 128)
	require.ErrorContains(t, err, "invalid billing projection event")
	require.Zero(t, n)
	stats, err = InspectBillingProjection(t.Context(), DB)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Pending)
	require.EqualValues(t, 64, stats.Delivered)
	require.Positive(t, stats.OldestPendingAgeSeconds)
	t.Log("64 concurrent events / 2016 quota, no replay double count, canceled guard rolled back, tampered event pending")
}

func TestBillingProjectionRejectsDuplicateProducer(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable TEST_MODEL_POSTGRES_DSN")
	}
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	require.NoError(t, MigrateBillingProjection(t.Context(), DB))
	owner := BillingFinalization{RequestID: "shadow-no-second-producer", UserID: 97002, Source: "wallet", State: BillingSettled}
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return enqueueBillingProjectionTx(tx, &owner, 17) }))
	require.ErrorContains(t, DB.Transaction(func(tx *gorm.DB) error { return enqueueBillingProjectionTx(tx, &owner, 17) }), "immutable event already exists")
	var count int64
	require.NoError(t, DB.Model(&BillingProjectionEvent{}).Where("request_id = ?", owner.RequestID).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
