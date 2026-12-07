package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SOURCE ONLY / UNRUN. This fixture, unlike the rollback-only helpers, WILL
// commit schema and synthetic money in a dedicated disposable PostgreSQL DB.
// It deliberately leaves those rows for inspection. A fresh DB is required
// per run; it never drops data, disables durability, or contacts an upstream.
const laneOuterCommitOptIn = "TEST_LANE_OUTER_COMMIT"

var errLaneFixtureCommitACK = errors.New("fixture committed but acknowledgement lost")
var errLaneFixtureCommitRejected = errors.New("fixture rejected before commit")

// TestMain calls this BEFORE gorm.Open/AutoMigrate when the explicit commit
// opt-in is present. Parse the driver's actual configuration, not only a URL
// hostname: libpq-style options/environment/fallback hosts must not redirect
// fixture DDL. Errors deliberately omit the DSN, credentials and server text.
func openLaneOuterCommitTestMainPool(dsn string) (*sql.DB, error) {
	fail := func() (*sql.DB, error) {
		return nil, errors.New("outer-commit fixture requires an empty owned loopback PostgreSQL database and restricted fixture role before any DDL")
	}
	if os.Getenv(laneOuterCommitOptIn) != "isolated-real-commit" || dsn == "" || os.Getenv("TEST_MODEL_MYSQL_DSN") != "" {
		return fail()
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || !net.ParseIP(cfg.Host).IsLoopback() || !strings.HasPrefix(cfg.Database, "newapi_lane_fixture_") ||
		!strings.HasPrefix(cfg.User, "newapi_lane_fixture_") || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return fail()
	}
	// This opt-in uses only literal loopback + sslmode=disable, no fallback,
	// no arbitrary startup options and no second DSN-based connection path.
	cfg.ConnectTimeout = 3 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.RuntimeParams = map[string]string{"application_name": "newapi_lane_outer_commit_fixture", "search_path": "public", "statement_timeout": "5000", "lock_timeout": "1000"}
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(8)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var allowed bool
	err = pool.QueryRowContext(ctx, `SELECT current_database()=$1 AND current_user=$2
	 AND pg_get_userbyid(d.datdba)=current_user AND NOT pg_is_in_recovery()
	 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
	 AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid)
	 AND current_setting('server_version_num') IN ('180006','180007')
	 AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on' AND current_setting('synchronous_commit')='on'
	 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	  WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema')
	 AND (SELECT count(*) FROM pg_stat_activity WHERE datid=d.oid AND backend_type='client backend')=1
	 FROM pg_database d JOIN pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User).Scan(&allowed)
	if err != nil || !allowed {
		_ = pool.Close()
		return fail()
	}
	return pool, nil
}

// The proxy changes only the result at the real database/sql COMMIT boundary.
// It does not fake SQL, rows, constraints, locks or a successful COMMIT. This
// models application-visible ambiguity, NOT a physical network/process crash.
type laneCommitFaultPool struct {
	*sql.Conn
	mode              string
	cancelAfter       context.CancelFunc
	begins, commits   int
	lastCommitApplied bool
}

var _ gorm.ConnPoolBeginner = (*laneCommitFaultPool)(nil)

func (p *laneCommitFaultPool) BeginTx(ctx context.Context, options *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.Conn.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	p.begins++
	p.lastCommitApplied = false
	mode, cancel := p.mode, p.cancelAfter
	p.mode, p.cancelAfter = "", nil
	return &laneCommitFaultTx{Tx: tx, pool: p, mode: mode, cancelAfter: cancel}, nil
}

type laneCommitFaultTx struct {
	*sql.Tx
	pool        *laneCommitFaultPool
	mode        string
	cancelAfter context.CancelFunc
}

func (tx *laneCommitFaultTx) Commit() error {
	tx.pool.commits++
	if tx.mode == "reject_before_commit" {
		return errors.Join(errLaneFixtureCommitRejected, tx.Tx.Rollback())
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	tx.pool.lastCommitApplied = true
	if tx.cancelAfter != nil {
		tx.cancelAfter()
	}
	if tx.mode == "lose_ack_after_commit" {
		return errLaneFixtureCommitACK
	}
	return nil
}

type laneCommittedPGFixture struct {
	write, read *gorm.DB
	pool        *laneCommitFaultPool
	store       *PaidLaneV1Store
	lookup      *PaidLaneV1Store
}

func laneCommittedPostgresFixture(t *testing.T) laneCommittedPGFixture {
	return laneCommittedPostgresFixtureFor(t, 30*time.Second)
}

func laneCommittedPostgresFixtureFor(t *testing.T, lifetime time.Duration) laneCommittedPGFixture {
	t.Helper()
	if os.Getenv(laneOuterCommitOptIn) != "isolated-real-commit" {
		t.Skip("requires explicit isolated real-commit opt-in and a fresh disposable PostgreSQL DB")
	}
	// TestMain has already checked this DSN is loopback and PG 18.6/18.7.
	require.NotEmpty(t, os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	require.NotNil(t, DB)
	require.Equal(t, "postgres", DB.Dialector.Name())
	require.False(t, common.RedisEnabled)
	require.GreaterOrEqual(t, lifetime, 30*time.Second)
	require.LessOrEqual(t, lifetime, 5*time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), lifetime)
	t.Cleanup(cancel)
	var name string
	require.NoError(t, DB.WithContext(ctx).Raw("SELECT current_database()").Scan(&name).Error)
	require.True(t, strings.HasPrefix(name, "newapi_lane_fixture_"), "refuse a non-fixture database")
	for _, setting := range []string{"fsync", "full_page_writes", "synchronous_commit"} {
		var value string
		require.NoError(t, DB.WithContext(ctx).Raw("SHOW "+setting).Scan(&value).Error)
		require.Equal(t, "on", value, "durability must not be disabled for this fixture")
	}
	var existing bool
	require.NoError(t, DB.WithContext(ctx).Raw("SELECT to_regclass('public.billing_lane_grants_v1') IS NOT NULL").Scan(&existing).Error)
	require.False(t, existing, "requires a fresh database; retained evidence must not be reused or erased")
	for _, table := range []string{"users", "tokens", "options", "balance_ledger", "balance_ledger_operations"} {
		var n int64
		require.NoError(t, DB.WithContext(ctx).Table(table).Count(&n).Error)
		require.Zero(t, n, "refuse existing account or money rows")
	}
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	openPinned := func() *sql.Conn {
		conn, err := sqlDB.Conn(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		_, err = conn.ExecContext(ctx, "SELECT set_config('lane_v1.fixture_mode','isolated',false), set_config('statement_timeout','5000',false), set_config('lock_timeout','1000',false)")
		require.NoError(t, err)
		return conn
	}
	openORM := func(pool gorm.ConnPool) *gorm.DB {
		db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		return db.WithContext(ctx)
	}
	pool := &laneCommitFaultPool{Conn: openPinned()}
	write, read := openORM(pool), openORM(openPinned())
	for _, db := range []*gorm.DB{write, read} {
		for _, setting := range []string{"fsync", "full_page_writes", "synchronous_commit"} {
			var value string
			require.NoError(t, db.Raw("SHOW "+setting).Scan(&value).Error)
			require.Equal(t, "on", value, "actual pinned session must preserve durability")
		}
		var inRecovery bool
		require.NoError(t, db.Raw("SELECT pg_is_in_recovery()").Scan(&inRecovery).Error)
		require.False(t, inRecovery)
	}
	// Independent fixed connections ensure fixture GUCs survive each outer
	// transaction and readback cannot observe an uncommitted writer transaction.
	var writerPID, readerPID int
	require.NoError(t, write.Raw("SELECT pg_backend_pid()").Scan(&writerPID).Error)
	require.NoError(t, read.Raw("SELECT pg_backend_pid()").Scan(&readerPID).Error)
	require.NotEqual(t, writerPID, readerPID)
	require.NoError(t, write.AutoMigrate(&BillingFinalization{}, &Option{}))
	var owners int64
	require.NoError(t, read.Model(&BillingFinalization{}).Count(&owners).Error)
	require.Zero(t, owners, "refuse existing finalization records")
	for _, name := range []string{"01-sealed-schema.sql", "02-sealed-lifecycle.sql", "05-sealed-funding.sql", "06-sealed-unused-return.sql", "08-sealed-fresh-owner-gate.sql", "09-sealed-terminal-usage-evidence.sql", "10-sealed-settlement-event.sql", "12-sealed-never-dispatched-cancellation.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", name))
		require.NoError(t, err)
		require.NoError(t, write.Exec(string(raw)).Error)
	}
	// This bypass exists only in the explicit empty-DB test body, never in a
	// production migration/constructor. Each delivered SQL retains CHECK(false).
	for _, table := range []string{"controls", "grants", "transfers", "usage_evidence", "settlement_events", "cancellation_events"} {
		require.NoError(t, write.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	require.NoError(t, write.Exec("ALTER TABLE public.billing_finalizations DROP CONSTRAINT billing_finalizations_lane_v1_sealed").Error)
	require.NoError(t, write.Create(&Option{Key: groupConfigVersionOptionKey, Value: "17"}).Error)
	cap := billingLaneV1LabCapability{isolatedFixture: true}
	return laneCommittedPGFixture{write: write, read: read, pool: pool, store: &PaidLaneV1Store{db: write, cap: cap}, lookup: &PaidLaneV1Store{db: read, cap: cap}}
}

func (f laneCommittedPGFixture) seed(t *testing.T, id string, observed bool) PaidLaneV1OwnerRef {
	t.Helper()
	digestID := sha256.Sum256([]byte(id))
	shortName := "lane-" + hex.EncodeToString(digestID[:6])
	user := User{Username: shortName, AffCode: shortName, Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Quota: 1000, QuotaPaid: 1000, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, f.write.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "fixture-not-a-real-key-" + id, Name: id, Group: "fixture-group", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, f.write.Create(&token).Error)
	b := billingLaneV1Binding{LaneID: id, Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id, TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
		var now int64
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, b, id+"-fund", 100, now+3600)
		return err
	}))
	_, quote, _, _ := laneV1SettlementPureFixture(t)
	raw, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	ref := PaidLaneV1OwnerRef{RequestID: id + "-req", LaneID: id, Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id, TokenFingerprint: b.TokenFingerprint, TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1, QuoteDigest: digest, Reserved: 20}
	r, err := f.store.Reserve(t.Context(), ref, raw, "127.0.0.1")
	require.NoError(t, err)
	require.True(t, r.Committed)
	require.False(t, r.Replayed)
	if observed {
		// These setup transitions really commit but perform NO transport.
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, fresh, err := markBillingLaneV1DispatchTx(tx, f.store.cap, ref, quote.OutboundDigest, "127.0.0.1")
			if err != nil {
				return err
			}
			if !fresh {
				return errBillingLaneV1Plan
			}
			return nil
		}))
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, err := observeBillingLaneV1TerminalUsageTx(tx, f.store.cap, ref, billingLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
				TerminalResponseDigest: sha256.Sum256([]byte(id + "-native-fixture")), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
			return err
		}))
	}
	return ref
}

func (f laneCommittedPGFixture) assertState(t *testing.T, ref PaidLaneV1OwnerRef, state string, available, held, spent, open, charges, cancellations int) {
	t.Helper()
	r, err := f.lookup.Lookup(t.Context(), ref)
	require.NoError(t, err)
	require.True(t, r.Committed)
	require.Equal(t, state, r.State)
	require.Empty(t, r.AccountingEventID, "readback alone is not a settlement acknowledgement")
	var g billingLaneV1Grant
	require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Take(&g).Error)
	require.Equal(t, available, g.PaidAvailable)
	require.Equal(t, available, g.KeyAvailable)
	require.Equal(t, held, g.Held)
	require.Equal(t, spent, g.Spent)
	require.Equal(t, open, g.OpenRequests)
	var user User
	var token Token
	require.NoError(t, f.read.First(&user, ref.UserID).Error)
	require.NoError(t, f.read.First(&token, ref.TokenID).Error)
	require.Equal(t, 900, user.QuotaPaid)
	require.Equal(t, 900, user.Quota)
	require.Equal(t, 900, token.RemainQuota)
	require.Equal(t, 7, token.UsedQuota, "no live counter projection or duplicate root debit")
	for table, expected := range map[string]int{"billing_lane_settlement_events_v1": charges, "billing_lane_cancellation_events_v1": cancellations} {
		var n int64
		require.NoError(t, f.read.Table("public."+table).Where("request_id=?", ref.RequestID).Count(&n).Error)
		require.EqualValues(t, expected, n)
	}
	var ledgerRows int64
	require.NoError(t, f.read.Model(&BalanceLedger{}).Where("user_id=?", ref.UserID).Count(&ledgerRows).Error)
	require.EqualValues(t, 1, ledgerRows, "only the original prefunding allocation touches root ledger")
}

func TestBillingLaneV1OuterCommitRecoveryPostgres(t *testing.T) {
	f := laneCommittedPostgresFixture(t)
	for _, mode := range []string{"normal", "lose_ack_after_commit", "cancel_after_commit", "reject_before_commit", "deferred_db_rejection"} {
		t.Run(mode, func(t *testing.T) {
			ref := f.seed(t, "fixture-commit-"+mode, true)
			if mode == "deferred_db_rejection" {
				// The actual PostgreSQL COMMIT must run a deferred check. The
				// helper/savepoint can succeed while the real transaction fails.
				require.NoError(t, f.write.Exec(`CREATE FUNCTION public.lane_fixture_reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$
				 BEGIN RAISE EXCEPTION 'fixture deferred commit rejection' USING ERRCODE='23514'; END $$;
				 CREATE CONSTRAINT TRIGGER lane_fixture_commit_reject AFTER INSERT ON public.billing_lane_settlement_events_v1
				 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.lane_fixture_reject_commit()`).Error)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.pool.mode = mode
			if mode == "cancel_after_commit" {
				f.pool.cancelAfter = cancel
			}
			begins, commits := f.pool.begins, f.pool.commits
			r, err := f.store.Settle(ctx, ref)
			require.Equal(t, begins+1, f.pool.begins)
			require.Equal(t, commits+1, f.pool.commits, "must use the real outer commit, not a savepoint")
			if mode == "normal" {
				require.NoError(t, err)
				require.True(t, r.Committed)
				require.False(t, r.Replayed)
				require.Equal(t, ref.RequestID, r.AccountingEventID)
			} else {
				require.Error(t, err)
				require.Equal(t, PaidLaneV1Receipt{}, r, "ambiguous/failure path returns no fabricated receipt")
			}
			rolledBack := mode == "reject_before_commit" || mode == "deferred_db_rejection"
			if rolledBack {
				if mode == "reject_before_commit" {
					require.ErrorIs(t, err, errLaneFixtureCommitRejected)
				} else {
					require.ErrorContains(t, err, "fixture deferred commit rejection")
				}
				require.False(t, f.pool.lastCommitApplied)
				f.assertState(t, ref, "lane_observed_v1", 80, 20, 0, 1, 0, 0)
			} else {
				require.True(t, f.pool.lastCommitApplied)
				f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
			}
			if mode == "lose_ack_after_commit" {
				require.ErrorIs(t, err, errLaneFixtureCommitACK)
			}
			if mode == "cancel_after_commit" {
				require.ErrorIs(t, err, context.Canceled)
			}
			if mode == "deferred_db_rejection" {
				require.NoError(t, f.write.Exec("DROP TRIGGER lane_fixture_commit_reject ON public.billing_lane_settlement_events_v1; DROP FUNCTION public.lane_fixture_reject_commit()").Error)
			}
			// Original ID only. Independent readback above neither dispatches nor
			// releases funds. Settlement recovery returns the immutable event.
			again, err := f.store.Settle(t.Context(), ref)
			require.NoError(t, err)
			require.True(t, again.Committed)
			require.Equal(t, !rolledBack, again.Replayed)
			require.Equal(t, 5, again.Actual)
			require.Equal(t, ref.RequestID, again.AccountingEventID)
			f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
			bad := ref
			bad.Generation++
			r, err = f.store.Settle(t.Context(), bad)
			require.Error(t, err)
			require.Equal(t, PaidLaneV1Receipt{}, r)
			f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		})
	}
	t.Run("cancelled_before_begin", func(t *testing.T) {
		ref := f.seed(t, "fixture-cancel-before", true)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		begins := f.pool.begins
		r, err := f.store.Settle(ctx, ref)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, PaidLaneV1Receipt{}, r)
		require.Equal(t, begins, f.pool.begins, "cancelled entry acquires no SQL transaction")
		f.assertState(t, ref, "lane_observed_v1", 80, 20, 0, 1, 0, 0)
	})
	t.Run("never_dispatched_cancellation_lost_ack", func(t *testing.T) {
		ref := f.seed(t, "fixture-cancel-ack", false)
		f.pool.mode = "lose_ack_after_commit"
		r, err := f.store.CancelBeforeDispatch(t.Context(), ref)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.True(t, f.pool.lastCommitApplied)
		require.Equal(t, PaidLaneV1CancellationReceipt{}, r)
		f.assertState(t, ref, "lane_refunded_v1", 100, 0, 0, 0, 0, 1)
		r, err = f.store.CancelBeforeDispatch(t.Context(), ref)
		require.NoError(t, err)
		require.True(t, r.Committed)
		require.True(t, r.Replayed)
		require.Equal(t, ref.RequestID, r.CancellationReceiptID)
		f.assertState(t, ref, "lane_refunded_v1", 100, 0, 0, 0, 0, 1)
	})
}
