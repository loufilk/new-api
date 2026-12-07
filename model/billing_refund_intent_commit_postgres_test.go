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

func TestBillingRefundIntentCommitAcknowledgementPostgres(t *testing.T) {
	for _, phase := range []string{"intent", "unsent_reservation_intent", "money"} {
		t.Run(phase, func(t *testing.T) {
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
			require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(encoded)))
			t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
			require.Equal(t, billingAdmissionCachedQueries, billingAdmissionRuntimeState.Load().queryMode)
			held, _ := refundIntentPGHeld(t, admin)
			var pid int
			require.NoError(t, DB.Raw("SELECT pg_catalog.pg_backend_pid()").Scan(&pid).Error)
			require.Positive(t, pid)
			if phase == "money" {
				ready, err := RequestBillingRefund(t.Context(), held)
				require.NoError(t, err)
				require.Equal(t, BillingRefundReady, ready.State)
			}
			before := initialWalletPGState(t, admin, held)
			fault.armed.Store(true)
			if phase != "money" {
				requestIntent := RequestBillingRefund
				if phase == "unsent_reservation_intent" {
					requestIntent = RequestUnsentReservationRefund
				}
				owner, intentErr := requestIntent(t.Context(), held)
				require.Nil(t, owner, "unknown intent COMMIT cannot publish an acknowledgement")
				err = intentErr
			} else {
				applied, moneyErr := ApplyBillingRefund(t.Context(), held.RequestID)
				require.False(t, applied, "unknown financial COMMIT cannot report a newly applied result")
				err = moneyErr
			}
			t.Logf("unused_refund_commit_wire phase=%s backend_pid=%d commit_writes=%d server_commit=%t server_idle=%t reply_lost=%t error_type=%T error=%v safe_to_retry=%t",
				phase, pid, fault.commits.Load(), fault.committed.Load(), fault.readyIdle.Load(), fault.replyLost.Load(), err, err, pgconn.SafeToRetry(err))
			require.EqualValues(t, 1, fault.commits.Load(), "the selected original transaction committed once before its reply was lost")
			require.True(t, fault.committed.Load())
			require.True(t, fault.readyIdle.Load())
			require.True(t, fault.replyLost.Load())
			require.ErrorIs(t, err, pgconn.ErrConnClosed)
			require.False(t, pgconn.SafeToRetry(err))
			users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, held.UserID)
			require.Zero(t, users, "a lost COMMIT acknowledgement releases the local queue")
			committed := initialWalletPGState(t, admin, held)
			if phase != "money" {
				before.Owners[0].State = BillingRefundReady
				require.GreaterOrEqual(t, committed.Owners[0].UpdatedAt, before.Owners[0].UpdatedAt)
				before.Owners[0].UpdatedAt = committed.Owners[0].UpdatedAt
				require.Equal(t, before, committed, "unknown intent outcome writes no financial rows")
				if phase == "unsent_reservation_intent" {
					replayed, replayErr := RequestUnsentReservationRefund(t.Context(), held)
					require.NoError(t, replayErr)
					require.Equal(t, BillingRefundReady, replayed.State)
					require.Equal(t, committed, initialWalletPGState(t, admin, held), "same-owner intent replay never moves money")
				}
				ready, err := GetReadyBillingRefunds(t.Context(), 10)
				require.NoError(t, err)
				require.Len(t, ready, 1)
				require.Equal(t, held.RequestID, ready[0].RequestID)
				applied, err := ApplyBillingRefund(t.Context(), ready[0].RequestID)
				require.NoError(t, err)
				require.True(t, applied, "the existing worker recovers the original committed intent")
			} else {
				require.Equal(t, BillingRefunded, committed.Owners[0].State)
				applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
				require.NoError(t, err)
				require.False(t, applied)
				require.Equal(t, committed, initialWalletPGState(t, admin, held))
			}
			after := initialWalletPGState(t, admin, held)
			require.Equal(t, 1000, after.User.Quota)
			require.Equal(t, 1000, after.Key.RemainQuota)
			require.Zero(t, after.Key.UsedQuota)
			require.Equal(t, BillingRefunded, after.Owners[0].State)
			require.Len(t, after.Ledger, 2)
			applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
			require.NoError(t, err)
			require.False(t, applied)
			assert.Equal(t, after, initialWalletPGState(t, admin, held))
			users, _, _ = selectedWalletGateCounts(&selectedWalletTransactions, held.UserID)
			assert.Zero(t, users)
		})
	}
}
