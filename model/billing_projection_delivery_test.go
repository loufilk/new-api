package model

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Uses a unique disposable schema, never clears other fixtures or app tables.
func deliveryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_MODEL_POSTGRES_DSN")
	if dsn == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires isolated TEST_MODEL_POSTGRES_DSN")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, u.Scheme)
	schema := fmt.Sprintf("delivery_test_%d", time.Now().UnixNano())
	require.NoError(t, DB.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, DB.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: u.String(), PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { pool.Close() })
	require.NoError(t, MigrateBillingProjection(t.Context(), db))
	require.NoError(t, MigrateBillingProjectionDelivery(t.Context(), db))
	require.NoError(t, MigrateBillingProjectionDelivery(t.Context(), db))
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
	_, err = ClaimBillingProjectionDeliveries(t.Context(), db, "fixture", hash, 2, 120*time.Second)
	require.Error(t, err)
}

func TestBillingProjectionDeliverySourceReadOnlyRoleActuallyClaims(t *testing.T) {
	db := deliveryTestDB(t)
	role := fmt.Sprintf("delivery_role_%d", time.Now().UnixNano())
	require.NoError(t, db.Exec("CREATE ROLE "+role+" NOLOGIN").Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DROP OWNED BY "+role).Error)
		require.NoError(t, DB.Exec("DROP ROLE "+role).Error)
	})
	var schema string
	require.NoError(t, db.Raw("SELECT current_schema()").Scan(&schema).Error)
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
