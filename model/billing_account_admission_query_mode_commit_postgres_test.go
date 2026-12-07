package model

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type preparedAdmissionCommitFault struct {
	dropCommit int32 // Zero keeps the intent-then-money fixture's second COMMIT.
	armed      atomic.Bool
	commits    atomic.Int32
	dropReply  atomic.Bool
	committed  atomic.Bool
	readyIdle  atomic.Bool
	replyLost  atomic.Bool
}

// The SQL driver and native transaction stay unchanged. Only the underlying
// loopback socket consumes the selected real COMMIT response before returning
// a transport error. Warm-up, intent and financial statements all reach PG.
type preparedAdmissionCommitConn struct {
	net.Conn
	fault *preparedAdmissionCommitFault
}

func (c *preparedAdmissionCommitConn) Write(data []byte) (int, error) {
	// pgx v5 sends an argument-free transaction COMMIT with simple Query,
	// regardless of the per-query mode used by the six selected reads.
	if c.fault.armed.Load() && bytes.Equal(data, []byte{'Q', 0, 0, 0, 11, 'c', 'o', 'm', 'm', 'i', 't', 0}) {
		drop := c.fault.dropCommit
		if drop == 0 {
			drop = 2
		}
		if c.fault.commits.Add(1) == drop {
			c.fault.dropReply.Store(true)
		}
	}
	return c.Conn.Write(data)
}

func (c *preparedAdmissionCommitConn) Read(data []byte) (int, error) {
	if !c.fault.dropReply.CompareAndSwap(true, false) {
		return c.Conn.Read(data)
	}
	defer c.Conn.Close()
	for range 8 {
		var header [5]byte
		if _, err := io.ReadFull(c.Conn, header[:]); err != nil {
			return 0, err
		}
		size := binary.BigEndian.Uint32(header[1:])
		if size < 4 || size > 1<<20 {
			return 0, errors.New("invalid isolated COMMIT response frame")
		}
		payload := make([]byte, size-4)
		if _, err := io.ReadFull(c.Conn, payload); err != nil {
			return 0, err
		}
		switch header[0] {
		case 'C':
			c.fault.committed.Store(bytes.Equal(payload, []byte("COMMIT\x00")))
		case 'Z':
			c.fault.readyIdle.Store(bytes.Equal(payload, []byte{'I'}))
			c.fault.armed.Store(false)
			if c.fault.committed.Load() && c.fault.readyIdle.Load() {
				c.fault.replyLost.Store(true)
				return 0, errMeasuredRefundCommitACK
			}
			return 0, errors.New("isolated transaction did not acknowledge COMMIT and idle")
		case 'E':
			return 0, errors.New("server rejected isolated COMMIT")
		}
	}
	return 0, errors.New("isolated COMMIT did not reach ReadyForQuery")
}

func TestBillingAdmissionPreparedRefundCommitAcknowledgementPostgres(t *testing.T) {
	admin, original, role := selectedWalletGatePGFixture(t)
	t.Setenv(billingAdmissionQueryModeEnvironment, billingAdmissionCachedQueryModeName)
	cfg, err := pgx.ParseConfig(preparedAdmissionTestDSN(t, original, "512"))
	require.NoError(t, err)
	require.True(t, net.ParseIP(cfg.Host).IsLoopback())
	require.Nil(t, cfg.TLSConfig)
	require.Empty(t, cfg.Fallbacks)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	fault := &preparedAdmissionCommitFault{}
	cfg.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		connection, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &preparedAdmissionCommitConn{Conn: connection, fault: fault}, nil
	}
	pool := stdlib.OpenDB(*cfg, stdlib.OptionBeforeConnect(billingAdmissionPreparedBeforeConnect))
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	DB = db
	t.Cleanup(func() { DB = original })
	manifest := installPreparedAdmissionTestEpoch(t, admin, role)
	encoded, err := common.Marshal(manifest)
	require.NoError(t, err)

	user := User{Username: "prepared-commit-owner", AffCode: "prepared-commit-owner", Quota: 1000, QuotaPaid: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, admin.Create(&user).Error)
	key := Token{UserId: user.Id, Key: "synthetic-prepared-commit-key", RemainQuota: 1000, Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, admin.Create(&key).Error)
	policy := BillingAccountAdmissionPolicy{UserID: user.Id, Enabled: true, MaxPending: 2, MaxReservedQuota: 200, Revision: 3}
	require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies VALUES(?,true,2,200,3)", user.Id).Error)
	owner, attempt, err := selectedWalletGateReserve(t.Context(), BillingFinalization{RequestID: "prepared-commit-owner", UserID: user.Id,
		Source: "wallet", TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}, policy, 100, nil)
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(encoded)))
	t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
	require.Equal(t, billingAdmissionCachedQueries, billingAdmissionRuntimeState.Load().queryMode)

	var pid int
	var statements []preparedAdmissionStatement
	for range 6 {
		require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			if err := billingAdmissionRuntimeState.Load().lock(tx); err != nil {
				return err
			}
			var current User
			if err := lockForUpdate(tx).First(&current, user.Id).Error; err != nil {
				return err
			}
			if _, err := readBillingAccountAdmissionQualifiedPolicyTx(tx, user.Id); err != nil {
				return err
			}
			if err := checkBillingAccountAdmissionQualifiedOutstandingTx(tx, owner, policy); err != nil {
				return err
			}
			empty, err := measuredWalletRefundEmptyBonusTx(tx, &current)
			if err != nil {
				return err
			}
			require.True(t, empty)
			pid, statements = readPreparedAdmissionStatements(t, tx)
			return nil
		}))
	}
	for _, query := range []string{billingAccountAdmissionQualifiedOutstandingSQL, billingAccountAdmissionQualifiedPolicySQL,
		ordinaryBillingAdmissionSessionSQL, measuredWalletRefundEmptyBonusSQL,
		billingAdmissionWriterEpochCatalogSQL, billingAdmissionWriterEpochCallSQL} {
		statement := preparedAdmissionStatementFor(t, statements, query)
		require.False(t, statement.fromSQL)
		require.GreaterOrEqual(t, statement.generic+statement.custom, int64(6))
		t.Logf("commit_loss_warm backend_pid=%d name=%s from_sql=false generic=%d custom=%d", pid, statement.name, statement.generic, statement.custom)
	}

	fault.armed.Store(true)
	recovery := BillingSettlementRecovery{Version: 1, AccountOrder: []string{string(AccountPaid)}}
	result, err := SettleMeasuredWalletRefund(t.Context(), owner, 70, recovery)
	t.Logf("cached_commit_wire_observation backend_pid=%d simple_commit_writes=%d server_commit=%t server_idle=%t reply_lost=%t error_type=%T error=%v safe_to_retry=%t",
		pid, fault.commits.Load(), fault.committed.Load(), fault.readyIdle.Load(), fault.replyLost.Load(), err, err, pgconn.SafeToRetry(err))
	require.True(t, fault.committed.Load(), "the real server returned CommandComplete COMMIT")
	require.True(t, fault.readyIdle.Load(), "the real server returned idle ReadyForQuery before its reply was lost")
	require.True(t, fault.replyLost.Load(), "the fault emitted its transport error only after consuming the committed server response")
	require.EqualValues(t, 2, fault.commits.Load(), "intent and money COMMIT both retained simple Query protocol")
	// In the pinned pgx v5.13 simple-query path, NextResult first peeks and
	// ignores the read error. peekMessage closes on that non-timeout error;
	// the following receiveMessage reports ErrConnClosed, safeToRetry=false.
	// The transport sentinel is therefore not the driver-visible contract.
	require.ErrorIs(t, err, pgconn.ErrConnClosed)
	require.False(t, pgconn.SafeToRetry(err), "a possibly committed money transaction is never safe for a fresh retry")
	assert.Equal(t, BillingWalletRefundSettlement{}, result, "unknown COMMIT must not hydrate funding or Applied")
	users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, owner.UserID)
	assert.Zero(t, users)

	type committedState struct {
		User       User
		Key        Token
		Owner      BillingFinalization
		Operations []BalanceLedgerOperation
		Ledger     []BalanceLedger
		Projection []BillingProjectionEvent
	}
	readCommitted := func() committedState {
		var state committedState
		require.NoError(t, admin.First(&state.User, user.Id).Error)
		require.NoError(t, admin.First(&state.Key, key.Id).Error)
		require.NoError(t, admin.First(&state.Owner, "request_id=?", owner.RequestID).Error)
		require.NoError(t, admin.Where("user_id=?", user.Id).Order("id").Find(&state.Operations).Error)
		require.NoError(t, admin.Where("user_id=?", user.Id).Order("id").Find(&state.Ledger).Error)
		require.NoError(t, admin.Where("user_id=?", user.Id).Order("request_id").Find(&state.Projection).Error)
		return state
	}
	committed := readCommitted()
	assert.Equal(t, 930, committed.User.Quota)
	assert.Equal(t, 930, committed.Key.RemainQuota)
	assert.Equal(t, 70, committed.User.UsedQuota)
	assert.Equal(t, 1, committed.User.RequestCount)
	assert.Equal(t, BillingSettled, committed.Owner.State)
	require.Len(t, committed.Projection, 1)
	replay, err := SettleMeasuredWalletRefund(t.Context(), owner, 70, recovery)
	require.NoError(t, err)
	assert.Equal(t, BillingWalletRefundSettlement{}, replay)
	assert.Equal(t, committed, readCommitted(), "terminal replay must preserve every original money and projection row")
	users, _, _ = selectedWalletGateCounts(&selectedWalletTransactions, owner.UserID)
	assert.Zero(t, users)
	t.Logf("cached_commit_ack_loss backend_pid=%d simple_commit_writes=%d server_commit=true server_idle=true replay_mutations=0", pid, fault.commits.Load())
}
