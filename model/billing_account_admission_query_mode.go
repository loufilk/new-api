package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/gorm"
)

const billingAdmissionQueryModeEnvironment = "BILLING_ACCOUNT_ADMISSION_QUERY_MODE"
const billingAdmissionCachedQueryModeName = "pgx-cache-v1"

type billingAdmissionQueryMode uint8

const (
	billingAdmissionSimpleQueries billingAdmissionQueryMode = iota
	billingAdmissionCachedQueries
)

// This is a transport opt-in for an operator-qualified direct PostgreSQL
// connection. A native pgx driver cannot prove that a remote pooler preserves
// protocol prepared statements. Empty configuration retains simple protocol.
func parseBillingAdmissionQueryMode(raw string) (billingAdmissionQueryMode, error) {
	switch raw {
	case "":
		return billingAdmissionSimpleQueries, nil
	case billingAdmissionCachedQueryModeName:
		return billingAdmissionCachedQueries, nil
	default:
		return billingAdmissionSimpleQueries, ErrBillingAccountAdmissionUnavailable
	}
}

// The primary opener installs this fixed check for every future physical
// connection in an opted-in pool. It neither changes the connector's config
// nor enables GORM's wrapping PrepareStmt mode.
func billingAdmissionPreparedBeforeConnect(ctx context.Context, cfg *pgx.ConnConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if cfg == nil || cfg.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol || cfg.StatementCacheCapacity <= 0 {
		return ErrBillingAccountAdmissionUnavailable
	}
	return nil
}

const billingAdmissionPreparedCanarySQL = `SELECT $1::pg_catalog.int8`
const billingAdmissionPreparedObservationSQL = `SELECT pg_catalog.count(*) = 1
 AND COALESCE(pg_catalog.bool_and(NOT from_sql),false)
 AND COALESCE(pg_catalog.sum(generic_plans+custom_plans),0) >= 2
 FROM pg_catalog.pg_prepared_statements WHERE statement = $1`

// Probe the actual root pool before publishing the immutable runtime mode.
// The canary uses pgx's protocol preparation and checks the same server session;
// it never reads financial authorization or creates a reusable policy result.
func probeBillingAdmissionPreparedPool(ctx context.Context, main *gorm.DB, pool *sql.DB) error {
	if ctx == nil || ctx.Err() != nil || DB != main || pool == nil || ordinaryBillingAdmissionMainPool(main) != pool {
		return ErrBillingAccountAdmissionUnavailable
	}
	connection, err := pool.Conn(ctx)
	if err != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	accepted := false
	defer func() {
		if !accepted {
			// Keep ownership until the final context/root check succeeds. A
			// cancellation after Raw's successful canary must not return that
			// physical connection to the pool either.
			_ = connection.Raw(func(raw any) error {
				if native, ok := raw.(*stdlib.Conn); ok && native != nil && native.Conn() != nil {
					closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					_ = native.Conn().Close(closeCtx)
				}
				return driver.ErrBadConn
			})
		}
		_ = connection.Close()
	}()
	err = connection.Raw(func(raw any) error {
		native, ok := raw.(*stdlib.Conn)
		if !ok || native == nil || native.Conn() == nil {
			return driver.ErrBadConn
		}
		conn := native.Conn()
		canaryAccepted := false
		defer func() {
			if !canaryAccepted {
				// A failed probe must discard its physical connection, including
				// when the startup context has already expired.
				closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = conn.Close(closeCtx)
			}
		}()
		if billingAdmissionPreparedBeforeConnect(ctx, conn.Config()) != nil {
			return driver.ErrBadConn
		}
		for _, expected := range []int64{41, 42} {
			var actual int64
			if conn.QueryRow(ctx, billingAdmissionPreparedCanarySQL, pgx.QueryExecModeCacheStatement, expected).Scan(&actual) != nil || actual != expected {
				return driver.ErrBadConn
			}
		}
		var prepared bool
		if conn.QueryRow(ctx, billingAdmissionPreparedObservationSQL, billingAdmissionPreparedCanarySQL).Scan(&prepared) != nil ||
			!prepared || ctx.Err() != nil || DB != main || ordinaryBillingAdmissionMainPool(main) != pool {
			return driver.ErrBadConn
		}
		canaryAccepted = true
		return nil
	})
	if err != nil || ctx.Err() != nil || DB != main || ordinaryBillingAdmissionMainPool(main) != pool {
		return ErrBillingAccountAdmissionUnavailable
	}
	accepted = true
	return nil
}

// Only these six fixed queries opt in. Every call still executes its complete
// SQL and binds the original arguments inside the original native transaction.
// The mode conveys no policy, epoch, permission, balance or empty-bonus proof.
func billingAdmissionQueryArguments(tx *gorm.DB, native *sql.Tx, query string, args ...any) ([]any, error) {
	runtime := billingAdmissionRuntimeState.Load()
	if runtime == nil || runtime.queryMode == billingAdmissionSimpleQueries {
		return args, nil
	}
	if runtime.queryMode != billingAdmissionCachedQueries || DB != runtime.main || runtime.pool == nil ||
		ordinaryBillingAdmissionMainPool(runtime.main) != runtime.pool ||
		!ordinaryBillingAdmissionStandardPostgres(tx) || tx.Config.ConnPool != runtime.pool ||
		native == nil || tx.Statement.ConnPool != native || tx.Statement.Context == nil || tx.Statement.Context.Err() != nil {
		return nil, ErrBillingAccountAdmissionUnavailable
	}
	switch query {
	case billingAccountAdmissionQualifiedOutstandingSQL, billingAccountAdmissionQualifiedPolicySQL,
		ordinaryBillingAdmissionSessionSQL, measuredWalletRefundEmptyBonusSQL,
		billingAdmissionWriterEpochCatalogSQL, billingAdmissionWriterEpochCallSQL:
	default:
		return nil, ErrBillingAccountAdmissionUnavailable
	}
	prepared := make([]any, len(args)+1)
	prepared[0] = pgx.QueryExecModeCacheStatement
	copy(prepared[1:], args)
	return prepared, nil
}
