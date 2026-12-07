package model

import (
	"context"
	"database/sql"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const laneGroupAuthorityTestDSN = "TEST_LANE_GROUP_AUTHORITY_POSTGRES_DSN"
const laneGroupAuthorityTestRole = "TEST_LANE_GROUP_AUTHORITY_CHILD_ROLE"

func openLaneGroupAuthorityPostgresFixture(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(laneGroupAuthorityTestDSN)
	if dsn == "" {
		t.Skip("requires an empty disposable loopback PostgreSQL fixture")
	}
	cfg, err := pgx.ParseConfig(dsn)
	require.True(t, err == nil, "invalid PostgreSQL fixture DSN")
	require.True(t, strings.HasPrefix(cfg.Database, "newapi_lane_fixture_"), "dedicated lane fixture database required")
	require.True(t, net.ParseIP(cfg.Host).IsLoopback(), "fixture must use loopback")
	for _, fallback := range cfg.Fallbacks {
		require.True(t, net.ParseIP(fallback.Host).IsLoopback(), "fixture fallback must use loopback")
	}
	cfg.ConnectTimeout = 3 * time.Second
	sqlDB := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var database string
	require.NoError(t, db.WithContext(ctx).Raw("SELECT current_database()").Scan(&database).Error)
	require.Equal(t, cfg.Database, database)
	return db
}

// Exercises PostgreSQL authority across OS processes (no shared config cache or
// runtime mutex). The child models an old writer that does not take the
// namespace advisory lock, but does advance the durable group version. This
// does NOT qualify writers that bypass both the version and the namespace.
func TestBillingLaneV1GroupAuthorityCrossProcessPostgres(t *testing.T) {
	db := openLaneGroupAuthorityPostgresFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db = db.WithContext(ctx)
	role := os.Getenv(laneGroupAuthorityTestRole)
	if role != "" {
		require.Contains(t, []string{"must_wait", "advance"}, role)
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout = '250ms'").Error; err != nil {
				return err
			}
			changed := tx.Table("public.options").Where(`"key" = ? AND value = ?`, groupConfigVersionOptionKey, "7").Update("value", "8")
			if changed.Error != nil {
				return changed.Error
			}
			if changed.RowsAffected != 1 {
				return ErrGroupConfigChanged
			}
			return nil
		})
		if role == "must_wait" {
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, "55P03", pgErr.Code, "the original version row must remain locked until reserve ends")
			return
		}
		require.NoError(t, err)
		return
	}

	// Refuse an existing options table: never change or clean up an actual DB.
	require.NoError(t, db.Exec(`CREATE TABLE public.options ("key" text PRIMARY KEY, value text NOT NULL)`).Error)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		require.NoError(t, db.WithContext(cleanup).Exec("DROP TABLE public.options").Error)
	})
	require.NoError(t, db.Table("public.options").Create(&Option{Key: groupConfigVersionOptionKey, Value: "7"}).Error)
	child := func(role string) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBillingLaneV1GroupAuthorityCrossProcessPostgres$", "-test.v")
		cmd.Env = append(os.Environ(), laneGroupAuthorityTestRole+"="+role)
		output, err := cmd.CombinedOutput()
		require.NoErrorf(t, err, "separate fixture process failed: %s", output)
	}
	user, token, grant, owner, rq := laneV1KeyFixture()
	reserve := db.Begin()
	require.NoError(t, reserve.Error)
	defer reserve.Rollback()
	authority, err := lockBillingLaneV1GroupAuthorityTx(reserve)
	require.NoError(t, err)
	budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, owner, authority, rq, 100)
	require.NoError(t, err)
	require.Positive(t, budget)
	child("must_wait")
	require.NoError(t, reserve.Commit().Error)

	// An older repeatable-read snapshot must not authorize version 7 after the
	// other process commits version 8, even if the frozen quote still matches 7.
	stale := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, stale.Error)
	defer stale.Rollback()
	var snapshot string
	require.NoError(t, stale.Raw(`SELECT value FROM public.options WHERE "key" = ?`, groupConfigVersionOptionKey).Scan(&snapshot).Error)
	require.Equal(t, "7", snapshot)
	child("advance")
	_, err = lockBillingLaneV1GroupAuthorityTx(stale)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "40001", pgErr.Code, "a pre-change transaction snapshot is not current policy evidence")
	require.NoError(t, stale.Rollback().Error)

	err = db.Transaction(func(tx *gorm.DB) error {
		authority, err := lockBillingLaneV1GroupAuthorityTx(tx)
		require.NoError(t, err)
		budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, owner, authority, rq, 100)
		require.Zero(t, budget)
		return err
	})
	require.ErrorIs(t, err, ErrGroupConfigChanged)
}
