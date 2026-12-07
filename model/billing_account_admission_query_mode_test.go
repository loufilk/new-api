package model

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingAdmissionQueryModeConfiguration(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		mode billingAdmissionQueryMode
		ok   bool
	}{
		{"", billingAdmissionSimpleQueries, true},
		{billingAdmissionCachedQueryModeName, billingAdmissionCachedQueries, true},
		{"simple", 0, false}, {"true", 0, false}, {"PGX-CACHE-V1", 0, false},
		{" pgx-cache-v1", 0, false}, {"pgx-cache-v1\n", 0, false}, {"pgx-cache-v2", 0, false},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			mode, err := parseBillingAdmissionQueryMode(tc.raw)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, tc.mode, mode)
			} else {
				require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			}
		})
	}
	require.Nil(t, billingAdmissionRuntimeState.Load())
	for _, mode := range []string{billingAdmissionCachedQueryModeName, "unknown"} {
		t.Run("no_manifest_"+mode, func(t *testing.T) {
			t.Setenv(billingAdmissionQueryModeEnvironment, mode)
			require.ErrorIs(t, ConfigureBillingAccountAdmissionRuntime(""), ErrBillingAccountAdmissionUnavailable)
			require.Nil(t, billingAdmissionRuntimeState.Load(), "a rejected mode must never publish a runtime")
		})
	}
	t.Run("default_without_manifest", func(t *testing.T) {
		t.Setenv(billingAdmissionQueryModeEnvironment, "")
		require.NoError(t, ConfigureBillingAccountAdmissionRuntime(""))
		require.Nil(t, billingAdmissionRuntimeState.Load())
	})
	t.Run("non_postgres_opener_refuses_opt_in", func(t *testing.T) {
		t.Setenv(billingAdmissionQueryModeEnvironment, billingAdmissionCachedQueryModeName)
		t.Setenv("TEST_PREPARED_MODE_DSN", "")
		db, _, err := chooseDBWithSQLiteDSN("TEST_PREPARED_MODE_DSN", false, ":memory:")
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		require.Nil(t, db)
	})
}

func TestBillingAdmissionPreparedBeforeConnect(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity int
		mode     pgx.QueryExecMode
		ok       bool
	}{
		{"default_capacity", 512, pgx.QueryExecModeSimpleProtocol, true},
		{"positive_small_capacity", 1, pgx.QueryExecModeSimpleProtocol, true},
		{"zero_capacity", 0, pgx.QueryExecModeSimpleProtocol, false},
		{"negative_capacity", -1, pgx.QueryExecModeSimpleProtocol, false},
		{"global_cache_mode", 512, pgx.QueryExecModeCacheStatement, false},
		{"global_extended_exec", 512, pgx.QueryExecModeExec, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &pgx.ConnConfig{StatementCacheCapacity: tc.capacity, DefaultQueryExecMode: tc.mode}
			before := *cfg
			err := billingAdmissionPreparedBeforeConnect(t.Context(), cfg)
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			}
			require.Equal(t, before, *cfg, "the hook validates instead of rewriting the original connector")
		})
	}
	require.ErrorIs(t, billingAdmissionPreparedBeforeConnect(t.Context(), nil), ErrBillingAccountAdmissionUnavailable)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, billingAdmissionPreparedBeforeConnect(ctx, &pgx.ConnConfig{}), context.Canceled)
}

func TestBillingAdmissionQueryModeNativeScope(t *testing.T) {
	db, tx := billingAdmissionFakePG(t)
	withOrdinaryAdmissionTestMain(t, db)
	pool := ordinaryBillingAdmissionMainPool(db)
	native := tx.Statement.ConnPool.(*sql.Tx)
	require.Nil(t, billingAdmissionRuntimeState.Load())
	t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
	original := []any{int64(7), "原始 request", int64(11)}
	plain, err := billingAdmissionQueryArguments(tx, native, billingAccountAdmissionQualifiedPolicySQL, original...)
	require.NoError(t, err)
	require.Equal(t, original, plain)
	require.Same(t, &original[0], &plain[0], "default mode preserves the existing argument slice")
	runtime := &billingAdmissionRuntime{main: db, pool: pool, queryMode: billingAdmissionCachedQueries}
	billingAdmissionRuntimeState.Store(runtime)
	for _, query := range []string{billingAccountAdmissionQualifiedOutstandingSQL, billingAccountAdmissionQualifiedPolicySQL,
		ordinaryBillingAdmissionSessionSQL, measuredWalletRefundEmptyBonusSQL,
		billingAdmissionWriterEpochCatalogSQL, billingAdmissionWriterEpochCallSQL} {
		prepared, err := billingAdmissionQueryArguments(tx, native, query, original...)
		require.NoError(t, err)
		require.Equal(t, pgx.QueryExecModeCacheStatement, prepared[0])
		require.Equal(t, original, prepared[1:])
		prepared[1] = "changed local slice"
		require.Equal(t, int64(7), original[0], "the mode helper must not mutate a caller's original arguments")
	}
	noParameters, err := billingAdmissionQueryArguments(tx, native, ordinaryBillingAdmissionSessionSQL)
	require.NoError(t, err)
	require.Equal(t, []any{pgx.QueryExecModeCacheStatement}, noParameters)
	for _, query := range []string{"SELECT 1", billingAccountAdmissionOutstandingAggregateSQL,
		billingAccountAdmissionQualifiedPolicySQL + " ", "UPDATE users SET quota=0"} {
		args, err := billingAdmissionQueryArguments(tx, native, query)
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		require.Nil(t, args)
	}
	for _, mode := range []string{"wrong_root", "wrong_pool", "wrong_native", "prepare_wrapper", "canceled", "unknown_runtime_mode"} {
		t.Run(mode, func(t *testing.T) {
			copyTx, config, statement := *tx, *tx.Config, *tx.Statement
			copyTx.Config, copyTx.Statement = &config, &statement
			selected := *runtime
			candidateNative := native
			switch mode {
			case "wrong_root":
				selected.main = db.Session(&gorm.Session{NewDB: true})
			case "wrong_pool":
				copyTx.Config.ConnPool = nil
			case "wrong_native":
				candidateNative = new(sql.Tx)
			case "prepare_wrapper":
				copyTx.PrepareStmt = true
			case "canceled":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				copyTx.Statement.Context = ctx
			case "unknown_runtime_mode":
				selected.queryMode = 99
			}
			billingAdmissionRuntimeState.Store(&selected)
			t.Cleanup(func() { billingAdmissionRuntimeState.Store(runtime) })
			args, err := billingAdmissionQueryArguments(&copyTx, candidateNative, ordinaryBillingAdmissionSessionSQL)
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			assert.Nil(t, args)
		})
	}
}
