package model

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Counts emitted GORM statements only in the new opt-in fixture. Do not print
// or save interpolated SQL, identifiers or hashes. This is not a latency metric.
type projectionGuardFixtureLog struct {
	logger.Interface
	writes, reads *int
}

func (l projectionGuardFixtureLog) Trace(_ context.Context, _ time.Time, sql func() (string, int64), _ error) {
	statement, _ := sql()
	statement = strings.ToLower(strings.TrimSpace(statement))
	switch {
	case strings.HasPrefix(statement, "insert into billing_projection_applied "):
		(*l.writes)++
	case strings.HasPrefix(statement, "select ") && strings.Contains(statement, `from "billing_projection_applied"`):
		(*l.reads)++
	}
}

func shadowGuardFixtureEvent(t *testing.T, db *gorm.DB, id string, settled, created, quota int64) BillingProjectionEvent {
	t.Helper()
	event := BillingProjectionEvent{
		RequestID: id, UserID: 70, TokenID: 90, Source: "wallet", ActualQuota: quota,
		SettledAt: settled, CreatedAt: created, Version: 1,
	}
	event.PayloadHash = billingProjectionHash(event)
	require.NoError(t, db.Create(&event).Error)
	return event
}

func TestBillingProjectionGuardBatchLateHistoryAndMixedReplay(t *testing.T) {
	// deliveryTestDB requires explicit production-aligned disposable PG18.6
	// before DDL, uses a unique schema and never clears persistent app tables.
	db := deliveryTestDB(t)
	const january = int64(1767225600) // 2026-01-01T00:00:00Z
	const march = int64(1772323200)   // 2026-03-01T00:00:00Z
	old := shadowGuardFixtureEvent(t, db, "z-old", january+60, january+60, 17)
	n, err := ProjectBillingBatch(t.Context(), db, 128)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id = ?", old.RequestID).
		Updates(map[string]any{"delivered_at": 0, "created_at": march + 120}).Error)

	// One old replay has a much later observer timestamp. A late source row
	// has an older timestamp. Both must use their original UTC settled bucket.
	late := shadowGuardFixtureEvent(t, db, "a-late", january+30, january+30, 29)
	current := shadowGuardFixtureEvent(t, db, "b-current", march+30, march+30, 41)
	writeN, readN := 0, 0
	observed := db.Session(&gorm.Session{Logger: projectionGuardFixtureLog{
		Interface: logger.Default.LogMode(logger.Silent), writes: &writeN, reads: &readN,
	}})
	n, err = ProjectBillingBatch(t.Context(), observed, 128)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.Equal(t, 1, writeN, "a mixed batch issues one guard insert")
	require.Equal(t, 1, readN, "a mixed batch verifies all prior guards with one read")

	assertState := func() {
		t.Helper()
		var guards []BillingProjectionApplied
		require.NoError(t, db.Order("request_id").Find(&guards).Error)
		require.Equal(t, []BillingProjectionApplied{
			{RequestID: late.RequestID, PayloadHash: late.PayloadHash},
			{RequestID: current.RequestID, PayloadHash: current.PayloadHash},
			{RequestID: old.RequestID, PayloadHash: old.PayloadHash},
		}, guards)
		var buckets []BillingProjectionBucket
		require.NoError(t, db.Order("bucket_start").Find(&buckets).Error)
		require.Equal(t, []BillingProjectionBucket{
			{BucketStart: january, UserID: 70, TokenID: 90, Source: "wallet", RequestCount: 2, TotalQuota: 46},
			{BucketStart: march, UserID: 70, TokenID: 90, Source: "wallet", RequestCount: 1, TotalQuota: 41},
		}, buckets)
		s, err := InspectBillingProjection(t.Context(), db)
		require.NoError(t, err)
		require.EqualValues(t, 0, s.Pending)
		require.EqualValues(t, 3, s.Delivered)
	}
	assertState()

	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id IN ?", []string{old.RequestID, late.RequestID, current.RequestID}).
		Update("delivered_at", 0).Error)
	writeN, readN = 0, 0
	n, err = ProjectBillingBatch(t.Context(), observed, 128)
	require.NoError(t, err)
	require.Equal(t, 3, n, "all valid replays are acknowledged, not re-applied")
	require.Equal(t, 1, writeN)
	require.Equal(t, 1, readN)
	assertState()
}

func TestBillingProjectionGuardBatchConflictRollsBackAllNewEvidence(t *testing.T) {
	db := deliveryTestDB(t)
	const at = int64(1767225600)
	old := shadowGuardFixtureEvent(t, db, "z-conflict", at+30, at+30, 17)
	n, err := ProjectBillingBatch(t.Context(), db, 128)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	previousHash := old.PayloadHash
	old.ActualQuota++
	old.PayloadHash = billingProjectionHash(old)
	// This prohibited mutation is applied only in the synthetic schema, to
	// exercise a valid source hash conflicting with an older stored guard.
	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id = ?", old.RequestID).
		Updates(map[string]any{"actual_quota": old.ActualQuota, "payload_hash": old.PayloadHash, "delivered_at": 0}).Error)
	fresh := shadowGuardFixtureEvent(t, db, "a-fresh", at+20, at+20, 29)

	n, err = ProjectBillingBatch(t.Context(), db, 128)
	require.ErrorContains(t, err, "billing projection replay payload conflict")
	require.Zero(t, n)
	var guards []BillingProjectionApplied
	require.NoError(t, db.Find(&guards).Error)
	require.Equal(t, []BillingProjectionApplied{{RequestID: old.RequestID, PayloadHash: previousHash}}, guards)
	var bucket BillingProjectionBucket
	require.NoError(t, db.Take(&bucket).Error)
	require.EqualValues(t, 1, bucket.RequestCount)
	require.EqualValues(t, 17, bucket.TotalQuota)
	var events []BillingProjectionEvent
	require.NoError(t, db.Order("request_id").Find(&events).Error)
	require.Equal(t, []BillingProjectionEvent{fresh, old}, events, "both rows remain pending with original observed source values")
}

func TestBillingProjectionGuardBatchFreshLimitDoesNotReadExistingGuards(t *testing.T) {
	db := deliveryTestDB(t)
	const at = int64(1767225600)
	events := make([]BillingProjectionEvent, 130)
	for i := range events {
		e := BillingProjectionEvent{
			RequestID: fmt.Sprintf("batch-%03d", i), UserID: 70, TokenID: 90, Source: "wallet",
			SettledAt: at + 30, CreatedAt: at + 30, ActualQuota: int64(i), Version: 1,
		}
		e.PayloadHash = billingProjectionHash(e)
		events[i] = e
	}
	require.NoError(t, db.Create(&events).Error)
	writeN, readN := 0, 0
	observed := db.Session(&gorm.Session{Logger: projectionGuardFixtureLog{
		Interface: logger.Default.LogMode(logger.Silent), writes: &writeN, reads: &readN,
	}})
	for _, want := range []int{128, 2, 0} {
		n, err := ProjectBillingBatch(t.Context(), observed, 128)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	require.Equal(t, 2, writeN, "one insert per nonempty committed batch")
	require.Zero(t, readN, "fresh-only batches do not need a guard read")
	var bucket BillingProjectionBucket
	require.NoError(t, db.Take(&bucket).Error)
	require.EqualValues(t, 130, bucket.RequestCount)
	require.EqualValues(t, 129*130/2, bucket.TotalQuota)
}

func TestBillingProjectionGuardBatchInvalidTailKeepsWholeBatchPending(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*BillingProjectionEvent)
	}{
		{"negative_charge", func(e *BillingProjectionEvent) { e.ActualQuota = -1 }},
		{"oversized_charge", func(e *BillingProjectionEvent) { e.ActualQuota = int64(common.MaxQuota) + 1 }},
		{"unknown_source", func(e *BillingProjectionEvent) { e.Source = "unsupported" }},
		{"unknown_version", func(e *BillingProjectionEvent) { e.Version = 2 }},
		{"missing_account", func(e *BillingProjectionEvent) { e.UserID = 0 }},
		{"missing_settled_time", func(e *BillingProjectionEvent) { e.SettledAt = 0 }},
		{"hash_corruption", func(e *BillingProjectionEvent) { e.PayloadHash = strings.Repeat("0", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := deliveryTestDB(t)
			const at = int64(1767225600)
			first := shadowGuardFixtureEvent(t, db, "a-valid", at+20, at+20, 29)
			invalid := BillingProjectionEvent{
				RequestID: "z-invalid", UserID: 70, TokenID: 90, Source: "wallet", ActualQuota: 17,
				SettledAt: at + 30, CreatedAt: at + 30, Version: 1,
			}
			tc.edit(&invalid)
			if tc.name != "hash_corruption" {
				invalid.PayloadHash = billingProjectionHash(invalid)
			}
			require.NoError(t, db.Create(&invalid).Error)
			n, err := ProjectBillingBatch(t.Context(), db, 128)
			require.ErrorContains(t, err, "invalid billing projection event")
			assert.Zero(t, n)
			var events []BillingProjectionEvent
			require.NoError(t, db.Order("request_id").Find(&events).Error)
			assert.Equal(t, []BillingProjectionEvent{first, invalid}, events)
			for _, table := range []any{&BillingProjectionApplied{}, &BillingProjectionBucket{}} {
				var count int64
				require.NoError(t, db.Model(table).Count(&count).Error)
				assert.Zero(t, count, "no guard or aggregate from the valid prefix may commit")
			}
			status, err := InspectBillingProjection(t.Context(), db)
			require.NoError(t, err)
			assert.EqualValues(t, 2, status.Pending)
			assert.Zero(t, status.Delivered)
		})
	}
}
