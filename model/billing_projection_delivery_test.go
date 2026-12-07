package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/projectiontestpg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Uses a unique disposable schema, never clears other fixtures or app tables.
var projectionFixtureConfig *pgx.ConnConfig

func deliveryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv(projectiontestpg.OptInEnv) != projectiontestpg.OptInValue || projectionFixtureConfig == nil || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires projection opt-in and checked TestMain PG18.6 config before any DDL")
	}
	cfg := projectionFixtureConfig.Copy()
	schema := fmt.Sprintf("delivery_test_%d", time.Now().UnixNano())
	require.NoError(t, DB.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		if err := projectiontestpg.PreDDL(tx, cfg, false); err != nil {
			return err
		}
		return tx.Exec("CREATE SCHEMA " + schema).Error
	}))
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		require.NoError(t, DB.WithContext(cleanupCtx).Transaction(func(tx *gorm.DB) error {
			if err := projectiontestpg.PreDDL(tx, cfg, false); err != nil {
				return err
			}
			return tx.Exec("DROP SCHEMA " + schema + " CASCADE").Error
		}))
	})
	cfg.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		if err := projectiontestpg.PreDDL(tx, cfg, false); err != nil {
			return err
		}
		if err := MigrateBillingProjection(t.Context(), tx); err != nil {
			return err
		}
		if err := MigrateBillingProjectionDelivery(t.Context(), tx); err != nil {
			return err
		}
		return MigrateBillingProjectionDelivery(t.Context(), tx)
	}))
	return db
}

func deliveryTestEvent(t *testing.T, db *gorm.DB, id string) BillingProjectionEvent {
	t.Helper()
	e := BillingProjectionEvent{RequestID: id, UserID: 7, TokenID: 9, Source: "wallet", ActualQuota: 14, SettledAt: 1764547501, CreatedAt: 1764547501, Version: 1}
	e.PayloadHash = billingProjectionHash(e)
	require.NoError(t, db.Create(&e).Error)
	return e
}

func TestBillingProjectionDeliveryLeaseEpochAndIndependentSource(t *testing.T) {
	db := deliveryTestDB(t)
	hash := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", hash))
	e := deliveryTestEvent(t, db, "one")
	first, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 4, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, first, 1)
	second, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 4, 120*time.Second)
	require.NoError(t, err)
	require.Empty(t, second)
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("sink_id=?", "fixture").Update("lease_until", 1).Error)
	second, err = ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 4, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Greater(t, second[0].Generation, first[0].Generation)
	ok, err := AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", hash, first[0])
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", hash, second[0])
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", hash, second[0])
	require.NoError(t, err)
	require.False(t, ok)
	var source BillingProjectionEvent
	require.NoError(t, db.First(&source, "request_id=?", e.RequestID).Error)
	require.Equal(t, e, source)
	require.Error(t, BindBillingProjectionSink(t.Context(), db, "fixture", strings.Repeat("b", 64)))
	// A late commit with an older event timestamp cannot be skipped by a high-water mark.
	deliveryTestEvent(t, db, "late")
	late, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 4, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, late, 1)
	require.Equal(t, "late", late[0].Event.RequestID)
}

func TestBillingProjectionDeliveryConcurrentClaimNoDoubleOwner(t *testing.T) {
	db := deliveryTestDB(t)
	hash := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", hash))
	deliveryTestEvent(t, db, "one")
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for range 4 {
		wg.Go(func() {
			c, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 1, 120*time.Second)
			require.NoError(t, err)
			mu.Lock()
			total += len(c)
			mu.Unlock()
		})
	}
	wg.Wait()
	require.Equal(t, 1, total)
}

func TestBillingProjectionDeliveryPartialACKAndTamper(t *testing.T) {
	db := deliveryTestDB(t)
	hash := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", hash))
	deliveryTestEvent(t, db, "one")
	deliveryTestEvent(t, db, "two")
	claims, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 2, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, claims, 2)
	ok, err := AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", hash, claims[0])
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("request_id=?", claims[1].Event.RequestID).Update("lease_until", 1).Error)
	replay, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 2, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, replay, 1)
	require.Equal(t, claims[1].Event.RequestID, replay[0].Event.RequestID)
	ok, err = AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", hash, claims[1])
	require.NoError(t, err)
	require.False(t, ok)
	// Simulate prohibited source mutation. The delivery cursor must not authorize it.
	changed := replay[0].Event
	changed.ActualQuota++
	changed.PayloadHash = billingProjectionHash(changed)
	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id=?", changed.RequestID).Updates(map[string]any{"actual_quota": changed.ActualQuota, "payload_hash": changed.PayloadHash}).Error)
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("request_id=?", changed.RequestID).Update("lease_until", 1).Error)
	conflicted, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", hash, 2, 120*time.Second)
	require.NoError(t, err)
	require.Empty(t, conflicted.Claims)
	require.Equal(t, 1, conflicted.Deferred)
	var saved BillingProjectionDelivery
	require.NoError(t, db.First(&saved, "sink_id=? AND request_id=?", "fixture", changed.RequestID).Error)
	require.Equal(t, replay[0].Event.PayloadHash, saved.PayloadHash)
	require.Equal(t, replay[0].Generation, saved.Generation)
	require.Zero(t, saved.DeliveredAt)
	require.Equal(t, ProjectionFailurePayloadConflict, saved.FailureCode)
}

func TestBillingProjectionDeliverySourceReadOnlyRoleActuallyClaims(t *testing.T) {
	db := deliveryTestDB(t)
	var schema string
	require.NoError(t, db.Raw("SELECT current_schema()").Scan(&schema).Error)
	role := fmt.Sprintf("delivery_role_%d", time.Now().UnixNano())
	require.NoError(t, db.Exec("CREATE ROLE "+role+" NOLOGIN").Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA "+schema+" FROM "+role).Error)
		require.NoError(t, DB.Exec("REVOKE ALL PRIVILEGES ON SCHEMA "+schema+" FROM "+role).Error)
		require.NoError(t, DB.Exec("DROP ROLE "+role).Error)
	})
	// PG16+ CREATEROLE does not give the creator SET membership by default.
	// Allow only this synthetic role switch without inheriting its grants.
	require.NoError(t, db.Exec("GRANT "+role+" TO CURRENT_USER WITH INHERIT FALSE, SET TRUE").Error)
	require.NoError(t, db.Exec("GRANT USAGE ON SCHEMA "+schema+" TO "+role).Error)
	require.NoError(t, db.Exec("GRANT SELECT ON billing_projection_events TO "+role).Error)
	require.NoError(t, db.Exec("GRANT SELECT,INSERT ON billing_projection_sinks TO "+role).Error)
	require.NoError(t, db.Exec("GRANT SELECT,INSERT,UPDATE ON billing_projection_deliveries TO "+role).Error)
	e := deliveryTestEvent(t, db, "least-privilege-positive")
	hash := strings.Repeat("a", 64)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL ROLE " + role).Error; err != nil {
			return err
		}
		if err := BindBillingProjectionSink(t.Context(), tx, "fixture", hash); err != nil {
			return err
		}
		c, err := ClaimBillingProjectionDeliveries(t.Context(), tx, "fixture", hash, 2, 120*time.Second)
		require.NoError(t, err)
		require.Len(t, c, 1)
		require.Equal(t, e.RequestID, c[0].Event.RequestID)
		ok, err := AcknowledgeBillingProjectionDelivery(t.Context(), tx, "fixture", hash, c[0])
		require.NoError(t, err)
		require.True(t, ok)
		return err
	}))
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL ROLE " + role).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE billing_projection_events SET actual_quota=0").Error
	})
	require.Error(t, err)
	var saved BillingProjectionEvent
	require.NoError(t, db.First(&saved, "request_id=?", e.RequestID).Error)
	require.Equal(t, e, saved)
}

func TestBillingProjectionDeliveryCorruptHeadDeferredNotSkipped(t *testing.T) {
	db := deliveryTestDB(t)
	destination := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", destination))
	bad := deliveryTestEvent(t, db, "a-corrupt")
	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id=?", bad.RequestID).Update("version", 2).Error)
	good := deliveryTestEvent(t, db, "b-healthy")
	first, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Empty(t, first.Claims)
	require.Equal(t, 1, first.Deferred)
	var deferred BillingProjectionDelivery
	require.NoError(t, db.First(&deferred, "request_id=?", bad.RequestID).Error)
	require.Zero(t, deferred.Generation)
	require.Zero(t, deferred.LeaseUntil)
	require.Zero(t, deferred.DeliveredAt)
	require.Equal(t, bad.PayloadHash, deferred.PayloadHash)
	require.Equal(t, ProjectionFailureInvalidSource, deferred.FailureCode)
	require.EqualValues(t, 1, deferred.FailureCount)
	require.Positive(t, deferred.RetryAfter)
	next, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, next.Claims, 1)
	require.Equal(t, good, next.Claims[0].Event)
	ok, err := AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", destination, next.Claims[0])
	require.NoError(t, err)
	require.True(t, ok)
	status, err := InspectBillingProjectionDelivery(t.Context(), db, "fixture", destination)
	require.NoError(t, err)
	require.EqualValues(t, 1, status.Pending)
	require.EqualValues(t, 1, status.Acknowledged)
	require.EqualValues(t, 1, status.FailedPending)
	require.EqualValues(t, 1, status.InvalidSource)
	// Clock advancement is fixture data, not a sleep or production skip cursor.
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("request_id=?", bad.RequestID).Update("retry_after", 1).Error)
	again, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Empty(t, again.Claims)
	require.Equal(t, 1, again.Deferred)
	var source BillingProjectionEvent
	require.NoError(t, db.First(&source, "request_id=?", bad.RequestID).Error)
	bad.Version = 2
	require.Equal(t, bad, source)
	require.NoError(t, db.First(&deferred, "request_id=?", bad.RequestID).Error)
	require.EqualValues(t, 2, deferred.FailureCount)
	require.Zero(t, deferred.DeliveredAt)
}

func TestBillingProjectionDeliveryUnknownDeferralFencedAndIdempotent(t *testing.T) {
	db := deliveryTestDB(t)
	destination := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", destination))
	e := deliveryTestEvent(t, db, "unknown")
	claims, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	var before BillingProjectionDelivery
	require.NoError(t, db.First(&before, "request_id=?", e.RequestID).Error)
	ok, err := DeferBillingProjectionDelivery(t.Context(), db, "fixture", strings.Repeat("b", 64), claims[0], ProjectionFailureInsertUnconfirmed)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = DeferBillingProjectionDelivery(t.Context(), db, "fixture", destination, claims[0], ProjectionFailureInsertUnconfirmed)
	require.NoError(t, err)
	require.True(t, ok)
	var after BillingProjectionDelivery
	require.NoError(t, db.First(&after, "request_id=?", e.RequestID).Error)
	require.Equal(t, before.PayloadHash, after.PayloadHash)
	require.Equal(t, before.Generation, after.Generation)
	require.Equal(t, before.LeaseUntil, after.LeaseUntil)
	require.Zero(t, after.DeliveredAt)
	require.GreaterOrEqual(t, after.RetryAfter, after.LeaseUntil)
	ok, err = DeferBillingProjectionDelivery(t.Context(), db, "fixture", destination, claims[0], ProjectionFailureInsertUnconfirmed)
	require.NoError(t, err)
	require.False(t, ok)
	var repeated BillingProjectionDelivery
	require.NoError(t, db.First(&repeated, "request_id=?", e.RequestID).Error)
	require.Equal(t, after, repeated)
	ok, err = AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", destination, claims[0])
	require.NoError(t, err)
	require.False(t, ok, "even a late positive HTTP response must not ACK a deferred generation")
	empty, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("request_id=?", e.RequestID).Updates(map[string]any{"lease_until": 1, "retry_after": 1}).Error)
	next, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.EqualValues(t, 1, next[0].PriorFailures)
	require.Greater(t, next[0].Generation, claims[0].Generation)
	ok, err = DeferBillingProjectionDelivery(t.Context(), db, "fixture", destination, claims[0], ProjectionFailureInsertUnconfirmed)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = AcknowledgeBillingProjectionDelivery(t.Context(), db, "fixture", destination, next[0])
	require.NoError(t, err)
	require.True(t, ok)
	var source BillingProjectionEvent
	require.NoError(t, db.First(&source, "request_id=?", e.RequestID).Error)
	require.Equal(t, e, source)
}

func TestBillingProjectionDeliveryGenerationExhaustedPreservesEvidence(t *testing.T) {
	db := deliveryTestDB(t)
	destination := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", destination))
	old := deliveryTestEvent(t, db, "a-exhausted")
	deliveryTestEvent(t, db, "b-healthy")
	original := BillingProjectionDelivery{SinkID: "fixture", RequestID: old.RequestID, PayloadHash: old.PayloadHash, Generation: int64(9223372036854775807), LeaseUntil: 1}
	require.NoError(t, db.Create(&original).Error)
	batch, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", destination, 2, 120*time.Second)
	require.NoError(t, err)
	require.Equal(t, 1, batch.Deferred)
	require.Len(t, batch.Claims, 1)
	require.Equal(t, "b-healthy", batch.Claims[0].Event.RequestID)
	var saved BillingProjectionDelivery
	require.NoError(t, db.First(&saved, "request_id=?", old.RequestID).Error)
	require.Equal(t, original.PayloadHash, saved.PayloadHash)
	require.Equal(t, original.Generation, saved.Generation)
	require.Equal(t, original.LeaseUntil, saved.LeaseUntil)
	require.Zero(t, saved.DeliveredAt)
	require.Equal(t, ProjectionFailureGenerationExhausted, saved.FailureCode)
}

func TestBillingProjectionDeliveryDeferralCancellationAndSQLFailure(t *testing.T) {
	db := deliveryTestDB(t)
	destination := strings.Repeat("a", 64)
	require.NoError(t, BindBillingProjectionSink(t.Context(), db, "fixture", destination))
	good := deliveryTestEvent(t, db, "a-good")
	claims, err := ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", destination, 1, 120*time.Second)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ok, err := DeferBillingProjectionDelivery(ctx, db, "fixture", destination, claims[0], ProjectionFailureInsertUnconfirmed)
	require.Error(t, err)
	require.False(t, ok)
	var saved BillingProjectionDelivery
	require.NoError(t, db.First(&saved, "request_id=?", good.RequestID).Error)
	require.Empty(t, saved.FailureCode)
	require.Zero(t, saved.RetryAfter)
	bad := deliveryTestEvent(t, db, "b-bad")
	require.NoError(t, db.Model(&BillingProjectionEvent{}).Where("request_id=?", bad.RequestID).Update("version", 2).Error)
	deliveryTestEvent(t, db, "c-healthy")
	require.NoError(t, db.Exec("ALTER TABLE billing_projection_deliveries ADD CONSTRAINT reject_fixture_deferral CHECK(failure_count=0)").Error)
	batch, err := ClaimBillingProjectionDeliveryBatch(t.Context(), db, "fixture", destination, 3, 120*time.Second)
	require.Error(t, err, "persistence failure must NOT become a successful skip")
	require.Empty(t, batch.Claims)
	require.Zero(t, batch.Deferred)
	var count int64
	require.NoError(t, db.Model(&BillingProjectionDelivery{}).Where("request_id IN ?", []string{"b-bad", "c-healthy"}).Count(&count).Error)
	require.Zero(t, count)
}

func TestBillingProjectionDeliveryAdditiveRetryMigrationPreservesOldRows(t *testing.T) {
	db := deliveryTestDB(t)
	require.NoError(t, db.Exec("DROP TABLE billing_projection_deliveries").Error)
	require.NoError(t, db.Exec(`CREATE TABLE billing_projection_deliveries (
 sink_id varchar(48) NOT NULL,request_id varchar(64) NOT NULL,payload_hash varchar(64) NOT NULL,
 generation bigint NOT NULL,lease_until bigint NOT NULL,delivered_at bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(sink_id,request_id))`).Error)
	require.NoError(t, db.Exec(`INSERT INTO billing_projection_deliveries VALUES (?,?,?,7,123,456)`, "fixture", "old-acked", strings.Repeat("a", 64)).Error)
	require.NoError(t, MigrateBillingProjectionDelivery(t.Context(), db))
	require.NoError(t, MigrateBillingProjectionDelivery(t.Context(), db))
	var saved BillingProjectionDelivery
	require.NoError(t, db.First(&saved, "request_id=?", "old-acked").Error)
	require.Equal(t, BillingProjectionDelivery{SinkID: "fixture", RequestID: "old-acked", PayloadHash: strings.Repeat("a", 64), Generation: 7, LeaseUntil: 123, DeliveredAt: 456}, saved)
}
