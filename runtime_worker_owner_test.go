package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestStandaloneWorkerOwnerRejectsSecondAndCancelsOnLossPostgreSQL(t *testing.T) {
	dsn := os.Getenv("TEST_PROCESS_ROLE_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_PROCESS_ROLE_POSTGRES_DSN to the isolated PG18.6 fixture")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, parsed.Scheme)
	require.Equal(t, "127.0.0.1", parsed.Hostname())
	require.NotNil(t, parsed.User)
	password, hasPassword := parsed.User.Password()
	require.True(t, hasPassword)
	require.Equal(t, "newapi_review", parsed.User.Username())
	require.Equal(t, "fixture-review-only", password)
	require.True(t, strings.HasPrefix(strings.TrimPrefix(parsed.Path, "/"), "newapi_review_"))
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	var version int
	require.NoError(t, db.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, 180006, version)
	schema := fmt.Sprintf("core_role_owner_%d", time.Now().UnixNano())
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP SCHEMA "+schema).Error) })
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	isolated, err := gorm.Open(postgres.Open(parsed.String()), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	isolatedPool, err := isolated.DB()
	require.NoError(t, err)
	isolatedPool.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = isolatedPool.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	first, err := acquireStandaloneWorkerOwner(ctx, isolated)
	require.NoError(t, err)
	t.Cleanup(first.close)
	second, err := acquireStandaloneWorkerOwner(ctx, isolated)
	require.Error(t, err)
	assert.Nil(t, second)
	require.NoError(t, first.check(ctx))
	first.close()

	owner, err := acquireStandaloneWorkerOwner(ctx, isolated)
	require.NoError(t, err, "closing a dedicated session must release its lock, not return a locked session to the pool")
	t.Cleanup(owner.close)
	app := newApplicationRuntime()
	app.pluginRefresh = lifecycle.NewGroup()
	workCancelled := make(chan struct{})
	require.True(t, app.workers.Go("accepted-owner-work", func(_, work context.Context) {
		<-work.Done()
		close(workCancelled)
	}))
	owner.monitor(app)
	var terminated bool
	require.NoError(t, db.Raw("SELECT pg_terminate_backend(?)", owner.backend).Scan(&terminated).Error)
	require.True(t, terminated)
	select {
	case err := <-owner.failures:
		require.ErrorContains(t, err, "ownership became uncertain")
	case <-ctx.Done():
		t.Fatal("lost PostgreSQL ownership was not observed")
	}
	select {
	case <-workCancelled:
	case <-ctx.Done():
		t.Fatal("accepted work did not receive ownership-loss cancellation")
	}
	assert.False(t, app.workers.Go("late-worker", func(context.Context, context.Context) {}))
	assert.False(t, app.pluginRefresh.Go("late-refresh", func(context.Context, context.Context) {}))
	response := httptest.NewRecorder()
	app.gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("lost owner admitted HTTP work") })).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	require.NoError(t, app.workers.Wait(ctx))
	require.NoError(t, app.pluginRefresh.Wait(ctx))
	replacement, err := acquireStandaloneWorkerOwner(ctx, isolated)
	require.NoError(t, err)
	require.NoError(t, replacement.check(ctx))
	replacement.close()
}
