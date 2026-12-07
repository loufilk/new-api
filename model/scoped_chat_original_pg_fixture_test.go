//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var scopedOriginalPGFixtureStore *ScopedChatClaimStore

func init() { scopedOriginalPGTestMain = runScopedOriginalPGMain }

func runScopedOriginalPGMain(m *testing.M) int {
	if !flag.Parsed() {
		flag.Parse()
	}
	countExplicit := false
	flag.Visit(func(f *flag.Flag) { countExplicit = countExplicit || f.Name == "test.count" })
	if !scopedoriginalpgqa.ExactSelectors(func(name string) (string, bool) {
		f := flag.Lookup(name)
		if f == nil {
			return "", false
		}
		return f.Value.String(), true
	}, countExplicit) {
		panic(errScopedOriginalPGFixture)
	}
	cfg, expected, err := scopedOriginalPGConfig()
	if err != nil {
		panic(errScopedOriginalPGFixture)
	}
	pool := stdlib.OpenDB(*cfg)
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
	if err != nil {
		panic(errScopedOriginalPGFixture)
	}
	lifetime, stop := context.WithTimeout(context.Background(), 40*time.Second)
	defer stop()
	if err := db.WithContext(lifetime).Transaction(func(tx *gorm.DB) error {
		return scopedOriginalPGPreflight(tx, cfg, lifetime, expected)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}); err != nil {
		panic(errScopedOriginalPGFixture)
	}
	store, err := newScopedChatClaimStoreForIsolatedWriter(lifetime, db, expected)
	if err != nil {
		panic(errScopedOriginalPGFixture)
	}
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	initCol()
	scopedOriginalPGFixtureStore = &store
	// No AutoMigrate, grants, roles, provider, listener or production startup.
	return m.Run()
}

// Real original wallet/Key hold, guarded claim, and one fixed native loopback
// receive/settlement on qualified PG, once eventually run. This does not
// exercise product TokenAuth, service worker scheduling, or a real provider.
func TestScopedChatOriginalPGFreshHold(t *testing.T) {
	store := scopedOriginalPGFixtureStore
	if store == nil {
		t.Skip("requires explicit dedicated original PG QA TestMain")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	const reserved, beginning = 100, 1000
	user := User{Username: "synthetic-scoped-original", AffCode: "scoped-orig", Status: common.UserStatusEnabled, Role: common.RoleCommonUser,
		Quota: beginning, QuotaPaid: beginning, CacheRevision: 1, AuthVersion: 1}
	var fixtureKey [32]byte
	_, err := rand.Read(fixtureKey[:])
	require.NoError(t, err)
	key := Token{Name: "synthetic-scoped-key", Key: hex.EncodeToString(fixtureKey[:]), Status: common.TokenStatusEnabled,
		RemainQuota: beginning, ExpiredTime: -1, CacheRevision: 1, Group: scopedchatmockqa.Group}
	require.NoError(t, DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := store.checkTx(tx); err != nil {
			return err
		}
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		key.UserId = user.Id
		if err := tx.Create(&key).Error; err != nil {
			return err
		}
		if err := tx.Create(&Channel{Id: scopedchatmockqa.Channel, Key: "", Name: "synthetic-scoped-no-credential"}).Error; err != nil {
			return err
		}
		return tx.Create(&Option{Key: groupConfigVersionOptionKey, Value: strconv.Itoa(scopedchatmockqa.PolicyVersion)}).Error
	}))

	// Keep another physical connection pinned across the writer's bounded
	// transaction and cold readback. This is the restricted runtime login,
	// used in read-only transaction mode, not independently audited role ACLs.
	pool, err := DB.DB()
	require.NoError(t, err)
	observer, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer observer.Close()
	var observerPID, writerPID int
	require.NoError(t, observer.QueryRowContext(ctx, `SELECT pg_catalog.pg_backend_pid()`).Scan(&observerPID))

	const requestID = "synthetic-scoped-original-hold"
	const rollbackID = "synthetic-scoped-original-rollback"
	authorization := BillingFinalization{RequestID: requestID, Source: "wallet", UserID: user.Id, TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}
	primary := newScopedOriginalPGClaimPlan(t, ctx, store, authorization, reserved, user, key)

	calls := 0
	walletAndKey := func(tx *gorm.DB, receipt *BillingFinalization) error {
		calls++
		if err := tx.Raw(`SELECT pg_catalog.pg_backend_pid()`).Row().Scan(&writerPID); err != nil {
			return err
		}
		if writerPID == observerPID {
			return errScopedOriginalPGFixture
		}
		debit, err := DebitQuotaTx(tx, LedgerEntry{UserId: receipt.UserID, Delta: reserved, Reason: LedgerReasonBillingPreConsume,
			ReferenceType: "relay", ReferenceId: receipt.RequestID, RequestId: receipt.RequestID, IdempotencyKey: "billing:preconsume:" + receipt.RequestID}, AccountPaid)
		if err != nil || debit == nil || debit.Replayed || debit.OperationID <= 0 {
			return errScopedOriginalPGFixture
		}
		shares, err := WalletRequestReceiptTx(tx, receipt.UserID, receipt.RequestID)
		if err != nil || len(shares) != 1 || shares[0] != (LedgerShare{Account: AccountPaid, Amount: reserved}) {
			return errScopedOriginalPGFixture
		}
		if err := ReserveBillingTokenTx(tx, receipt, reserved, false); err != nil {
			return err
		}
		receipt.SourceHeld, receipt.TokenHeld, receipt.Paid = shares[0].Amount, reserved, shares[0].Amount
		return nil
	}

	receiver := primary.receiver(t, ctx)
	held, attempt, err := reserveBillingFinalization(ctx, authorization, nil, reserved, walletAndKey, receiver)
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	require.True(t, attempt.FreshInitialPrepared)
	require.NotNil(t, attempt.scopedChatFreshAck, "only the original native COMMIT writes this opaque ACK")
	require.Same(t, receiver, attempt.scopedChatFreshAck.receiver)
	require.NoError(t, ctx.Err(), "hold timeout cleanup cannot cancel ingress")
	require.Equal(t, BillingHeld, held.State)

	replayCtx, cancelReplay := context.WithCancel(ctx)
	defer cancelReplay()
	_, replay, err := reserveBillingFinalization(replayCtx, authorization, nil, reserved, walletAndKey, primary.receiver(t, replayCtx))
	require.NoError(t, err)
	require.False(t, replay.Applied)
	require.Nil(t, replay.scopedChatFreshAck)
	require.Equal(t, 1, calls, "an existing hold must not reach original accounting callbacks")

	rollbackAuth := authorization
	rollbackAuth.RequestID = rollbackID
	rollbackCtx, cancelRollback := context.WithCancel(ctx)
	defer cancelRollback()
	rollback := errors.New("synthetic original PG rollback before COMMIT")
	rollbackPlan := newScopedOriginalPGClaimPlan(t, ctx, store, rollbackAuth, reserved, user, key)
	_, rejected, err := reserveBillingFinalization(rollbackCtx, rollbackAuth, nil, reserved, func(tx *gorm.DB, receipt *BillingFinalization) error {
		if err := walletAndKey(tx, receipt); err != nil {
			return err
		}
		return rollback
	}, rollbackPlan.receiver(t, rollbackCtx))
	require.ErrorIs(t, err, rollback)
	require.Nil(t, rejected.scopedChatFreshAck)
	require.Equal(t, 2, calls)

	read, err := observer.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	require.NoError(t, err)
	defer read.Rollback()
	var ownerState string
	var sourceHeld, tokenHeld, paid, remaining, used, rows, rolledBackRows, headers, rolledBackHeaders int
	err = read.QueryRowContext(ctx, `SELECT f.state, f.source_held, f.token_held, u.quota_paid, k.remain_quota, k.used_quota,
 (SELECT count(*) FROM public.balance_ledger WHERE request_id=$1 AND reason=$2),
 (SELECT count(*) FROM public.balance_ledger WHERE request_id=$3) + (SELECT count(*) FROM public.billing_finalizations WHERE request_id=$3),
 (SELECT count(*) FROM public.balance_ledger_operations o JOIN public.balance_ledger l ON l.operation_id=o.id AND l.user_id=o.user_id
   WHERE o.idempotency_key='billing:preconsume:'||$1 AND l.request_id=$1 AND o.user_id=$4),
 (SELECT count(*) FROM public.balance_ledger_operations WHERE idempotency_key='billing:preconsume:'||$3)
 FROM public.billing_finalizations f JOIN public.users u ON u.id=f.user_id JOIN public.tokens k ON k.id=f.token_id AND k.user_id=f.user_id
 WHERE f.request_id=$1 AND f.user_id=$4 AND f.token_id=$5`, requestID, LedgerReasonBillingPreConsume, rollbackID, user.Id, key.Id).
		Scan(&ownerState, &sourceHeld, &tokenHeld, &paid, &remaining, &used, &rows, &rolledBackRows, &headers, &rolledBackHeaders)
	require.NoError(t, err)
	require.NoError(t, read.Commit())
	require.Equal(t, BillingHeld, ownerState)
	require.Equal(t, reserved, sourceHeld)
	require.Equal(t, reserved, tokenHeld)
	require.Equal(t, beginning-reserved, paid)
	require.Equal(t, beginning-reserved, remaining)
	require.Equal(t, reserved, used)
	require.Equal(t, 1, rows)
	require.Zero(t, rolledBackRows)
	require.Equal(t, 1, headers)
	require.Zero(t, rolledBackHeaders)

	checkBillingAccountAdmissionPGFixture(t, ctx, store, observer, user, key)

	boundScopedOriginalPGClaimCheck(t, ctx, observer, primary, held, attempt, replay, user, key, beginning, walletAndKey)
}
