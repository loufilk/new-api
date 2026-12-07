package model

import (
	"context"
	"net"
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

func TestInitialWalletReservationCommitAcknowledgementPostgres(t *testing.T) {
	admin, original, role := selectedWalletGatePGFixture(t)
	t.Setenv(billingAdmissionQueryModeEnvironment, billingAdmissionCachedQueryModeName)
	cfg, err := pgx.ParseConfig(preparedAdmissionTestDSN(t, original, "512"))
	require.NoError(t, err)
	require.True(t, net.ParseIP(cfg.Host).IsLoopback())
	require.Nil(t, cfg.TLSConfig)
	require.Empty(t, cfg.Fallbacks)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	fault := &preparedAdmissionCommitFault{dropCommit: 1}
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
	auth, policy := initialWalletPGSeed(t, admin)
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(encoded)))
	t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
	require.Equal(t, billingAdmissionCachedQueries, billingAdmissionRuntimeState.Load().queryMode)
	order := []string{"reward", "paid"}
	warm := auth
	warm.RequestID += "-warm"
	warmed, err := ReserveInitialWalletWithAccountAdmission(t.Context(), warm, 100, policy, order, false)
	require.NoError(t, err)
	require.True(t, warmed.Attempt.Applied)
	var pid int
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var statements []preparedAdmissionStatement
		pid, statements = readPreparedAdmissionStatements(t, tx)
		for _, query := range []string{billingAccountAdmissionQualifiedOutstandingSQL, measuredWalletRefundEmptyBonusSQL} {
			statement := preparedAdmissionStatementFor(t, statements, query)
			require.False(t, statement.fromSQL)
			require.Positive(t, statement.generic+statement.custom)
		}
		return nil
	}))
	fault.armed.Store(true)
	result, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, 100, policy, order, false)
	t.Logf("initial_commit_wire_observation backend_pid=%d simple_commit_writes=%d server_commit=%t server_idle=%t reply_lost=%t error_type=%T error=%v safe_to_retry=%t",
		pid, fault.commits.Load(), fault.committed.Load(), fault.readyIdle.Load(), fault.replyLost.Load(), err, err, pgconn.SafeToRetry(err))
	require.EqualValues(t, 1, fault.commits.Load())
	require.True(t, fault.committed.Load())
	require.True(t, fault.readyIdle.Load())
	require.True(t, fault.replyLost.Load())
	require.ErrorIs(t, err, pgconn.ErrConnClosed)
	require.False(t, pgconn.SafeToRetry(err))
	assert.False(t, result.Attempt.Applied)
	assert.True(t, result.Attempt.FreshInitialPrepared, "only this undispatched invocation may use its original owner recovery barrier")
	assert.Zero(t, result.TotalAfter, "a lost COMMIT acknowledgement must not publish its prepared balance")
	assert.Equal(t, BillingHeld, result.Receipt.State)
	committed := initialWalletPGState(t, admin, auth)
	assert.Equal(t, 800, committed.User.Quota)
	assert.Equal(t, 800, committed.Key.RemainQuota)
	require.Len(t, committed.Owners, 2)
	replay, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, 100, policy, order, false)
	require.NoError(t, err)
	assert.False(t, replay.Attempt.Applied)
	assert.False(t, replay.Attempt.FreshInitialPrepared)
	assert.Zero(t, replay.TotalAfter)
	assert.Equal(t, committed, initialWalletPGState(t, admin, auth))
	ready, err := RequestBillingRefund(t.Context(), result.Receipt)
	require.NoError(t, err)
	require.Equal(t, BillingRefundReady, ready.State)
	applied, err := ApplyBillingRefund(t.Context(), auth.RequestID)
	require.NoError(t, err)
	require.True(t, applied)
	refunded := initialWalletPGState(t, admin, auth)
	assert.Equal(t, 900, refunded.User.Quota)
	assert.Equal(t, 900, refunded.Key.RemainQuota)
	applied, err = ApplyBillingRefund(t.Context(), auth.RequestID)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, refunded, initialWalletPGState(t, admin, auth))
	users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, auth.UserID)
	assert.Zero(t, users)
}
