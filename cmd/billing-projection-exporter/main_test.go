package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/projectiontestpg"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestProjectionDeliveryGroupsSeparatePoisonedRetries(t *testing.T) {
	claim := func(id string, failures int64) model.BillingProjectionClaim {
		return model.BillingProjectionClaim{Event: model.BillingProjectionEvent{RequestID: id}, Generation: 4, PriorFailures: failures}
	}
	a, b, c, d := claim("retry-a", 1), claim("new-b", 0), claim("retry-c", 3), claim("new-d", 0)
	require.Equal(t, [][]model.BillingProjectionClaim{{b, d}, {a}, {c}}, projectionDeliveryGroups([]model.BillingProjectionClaim{a, b, c, d}))
	require.Empty(t, projectionDeliveryGroups(nil))
	require.Equal(t, [][]model.BillingProjectionClaim{{a}, {c}}, projectionDeliveryGroups([]model.BillingProjectionClaim{a, c}))
}

// Explicit disposable, literal-loopback PostgreSQL only. This fixture does not
// read a production DSN fallback or start a database. Authoring it does NOT run it.
func exportTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv(projectiontestpg.OptInEnv) == "" {
		t.Skip("requires explicit isolated projection PG18.6 authorization")
	}
	cfg, err := projectiontestpg.Config(os.Getenv("TEST_PROJECTION_EXPORT_POSTGRES_DSN"))
	require.NoError(t, err)
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	admin, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	schema := fmt.Sprintf("export_retry_%d", time.Now().UnixNano())
	require.NoError(t, admin.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		if err := projectiontestpg.PreDDL(tx, cfg, true); err != nil {
			return err
		}
		return tx.Exec("CREATE SCHEMA " + schema).Error
	}))
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		require.NoError(t, admin.WithContext(cleanupCtx).Transaction(func(tx *gorm.DB) error {
			if err := projectiontestpg.PreDDL(tx, cfg, false); err != nil {
				return err
			}
			return tx.Exec("DROP SCHEMA " + schema + " CASCADE").Error
		}))
	})
	scoped := cfg.Copy()
	scoped.RuntimeParams["search_path"] = schema
	fixturePool := stdlib.OpenDB(*scoped)
	fixturePool.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, fixturePool.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: fixturePool, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		if err := projectiontestpg.PreDDL(tx, scoped, true); err != nil {
			return err
		}
		if err := model.MigrateBillingProjection(t.Context(), tx); err != nil {
			return err
		}
		return model.MigrateBillingProjectionDelivery(t.Context(), tx)
	}))
	return db
}

func exportTestEvent(t *testing.T, db *gorm.DB, id string) model.BillingProjectionEvent {
	t.Helper()
	e := model.BillingProjectionEvent{RequestID: id, UserID: 7, TokenID: 9, Source: "wallet", ActualQuota: 14, SettledAt: 1764547501, CreatedAt: 1764547501, Version: 1}
	raw, err := common.Marshal([]any{e.Version, e.RequestID, e.UserID, e.TokenID, e.Source, e.ActualQuota, e.SettledAt})
	require.NoError(t, err)
	digest := sha256.Sum256(raw)
	e.PayloadHash = hex.EncodeToString(digest[:])
	require.NoError(t, db.Create(&e).Error)
	return e
}

func TestProjectionExportRealPGPoisonedBatchDoesNotStarveHealthyRows(t *testing.T) {
	db := exportTestDB(t)
	var mu sync.Mutex
	var attempts [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(500)
			return
		}
		ids := []string{}
		poison := false
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var e billingprojection.Event
			if common.Unmarshal([]byte(line), &e) != nil {
				w.WriteHeader(400)
				return
			}
			ids = append(ids, e.RequestID)
			if e.RequestID == "b-poison" {
				poison = true
			}
		}
		mu.Lock()
		attempts = append(attempts, ids)
		mu.Unlock()
		if poison {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("X-ClickHouse-Query-Id", r.URL.Query().Get("query_id"))
		w.WriteHeader(200)
	}))
	t.Cleanup(server.Close)
	target, err := url.Parse(server.URL)
	require.NoError(t, err)
	sink, err := billingprojection.New(billingprojection.Config{Endpoint: server.URL, AllowedHostname: target.Hostname(), Database: "isolated", Table: "events", Namespace: "fixture", AllowLoopbackHTTP: true, Timeout: time.Second})
	require.NoError(t, err)
	a := exportTestEvent(t, db, "a bad-wire-id")
	b := exportTestEvent(t, db, "b-poison")
	c := exportTestEvent(t, db, "c-healthy")
	first, err := exportBatch(t.Context(), db, sink, "fixture", 4, "fixture")
	require.NoError(t, err)
	require.Equal(t, exportResult{Claimed: 3, Deferred: 3}, first)
	status, err := model.InspectBillingProjectionDelivery(t.Context(), db, "fixture", sink.DestinationHash())
	require.NoError(t, err)
	require.EqualValues(t, 3, status.FailedPending)
	require.Zero(t, status.Acknowledged)
	require.EqualValues(t, 1, status.WireRejected)
	require.EqualValues(t, 2, status.InsertUnconfirmed)
	// Expire fixture claims/deferrals without sleeping. Only this test role may
	// change them; the real exporter cannot release an unknown delivery early.
	require.NoError(t, db.Model(&model.BillingProjectionDelivery{}).Where("sink_id=?", "fixture").Updates(map[string]any{"lease_until": 1, "retry_after": 1}).Error)
	d := exportTestEvent(t, db, "d-fresh")
	second, err := exportBatch(t.Context(), db, sink, "fixture", 4, "fixture")
	require.NoError(t, err)
	require.Equal(t, exportResult{Claimed: 4, Acknowledged: 2, Deferred: 2}, second)
	mu.Lock()
	got := append([][]string(nil), attempts...)
	mu.Unlock()
	require.Equal(t, [][]string{{"b-poison", "c-healthy"}, {"d-fresh"}, {"b-poison"}, {"c-healthy"}}, got)
	for _, original := range []model.BillingProjectionEvent{a, b, c, d} {
		var saved model.BillingProjectionEvent
		require.NoError(t, db.First(&saved, "request_id=?", original.RequestID).Error)
		require.Equal(t, original, saved, "consumer must never advance PG shadow or change evidence")
	}
	status, err = model.InspectBillingProjectionDelivery(t.Context(), db, "fixture", sink.DestinationHash())
	require.NoError(t, err)
	require.EqualValues(t, 2, status.Pending)
	require.EqualValues(t, 2, status.Acknowledged)
	require.EqualValues(t, 2, status.FailedPending)
}

func TestProjectionExportRealPGUnknownHTTP200CannotACK(t *testing.T) {
	db := exportTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The sink might have persisted data, but this response does not confirm it.
		w.Header().Set("X-ClickHouse-Query-Id", "wrong-query")
		w.WriteHeader(200)
	}))
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	sink, err := billingprojection.New(billingprojection.Config{Endpoint: server.URL, AllowedHostname: u.Hostname(), Database: "isolated", Table: "events", Namespace: "fixture", AllowLoopbackHTTP: true, Timeout: time.Second})
	require.NoError(t, err)
	e := exportTestEvent(t, db, "unknown")
	result, err := exportBatch(t.Context(), db, sink, "fixture", 1, "fixture")
	require.NoError(t, err)
	require.Equal(t, exportResult{Claimed: 1, Deferred: 1}, result)
	var saved model.BillingProjectionDelivery
	require.NoError(t, db.First(&saved, "request_id=?", e.RequestID).Error)
	require.Zero(t, saved.DeliveredAt)
	require.Equal(t, model.ProjectionFailureInsertUnconfirmed, saved.FailureCode)
	require.GreaterOrEqual(t, saved.RetryAfter, saved.LeaseUntil)
	second, err := exportBatch(t.Context(), db, sink, "fixture", 1, "fixture")
	require.NoError(t, err)
	require.Equal(t, exportResult{}, second, "no immediate HTTP replay while deferred")
	status, err := model.InspectBillingProjectionDelivery(t.Context(), db, "fixture", sink.DestinationHash())
	require.NoError(t, err)
	require.EqualValues(t, 1, status.FailedPending, "zero batch counters must not mean backlog cleared")
}
