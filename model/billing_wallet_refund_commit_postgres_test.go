package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var errMeasuredRefundCommitACK = errors.New("synthetic measured refund committed without acknowledgement")

// Fault only the driver COMMIT result, after PostgreSQL has really committed.
// database/sql still supplies the native *sql.DB and *sql.Tx used by the code
// under test. This models application-visible ACK ambiguity, not a crash.
type measuredRefundCommitConnector struct {
	driver.Connector
	begins atomic.Int32
	lost   atomic.Bool
}

func (c *measuredRefundCommitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	connection, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	native, ok := connection.(*stdlib.Conn)
	if !ok {
		_ = connection.Close()
		return nil, errors.New("measured refund fixture requires native PGX connection")
	}
	return &measuredRefundCommitConn{Conn: native, fault: c}, nil
}

type measuredRefundCommitConn struct {
	*stdlib.Conn
	fault *measuredRefundCommitConnector
}

func (c *measuredRefundCommitConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &measuredRefundCommitTx{Tx: tx, fault: c.fault, loseACK: c.fault.begins.Add(1) == 2}, nil
}

type measuredRefundCommitTx struct {
	driver.Tx
	fault   *measuredRefundCommitConnector
	loseACK bool
}

func (tx *measuredRefundCommitTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	if tx.loseACK {
		tx.fault.lost.Store(true)
		return errMeasuredRefundCommitACK
	}
	return nil
}

func TestMeasuredWalletRefundCommitAcknowledgementPostgres(t *testing.T) {
	f := measuredRefundPostgresFixture(t, false)
	config, err := pgx.ParseConfig(os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	require.NoError(t, err)
	require.True(t, net.ParseIP(config.Host).IsLoopback())
	require.Nil(t, config.TLSConfig)
	require.Empty(t, config.Fallbacks)
	config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	connector := &measuredRefundCommitConnector{Connector: stdlib.GetConnector(*config)}
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	faultDB, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	original := DB
	DB = faultDB
	t.Cleanup(func() { DB = original })
	result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
	require.ErrorIs(t, err, errMeasuredRefundCommitACK)
	require.True(t, connector.lost.Load(), "actual money transaction COMMIT completed before the error")
	assert.Equal(t, BillingWalletRefundSettlement{}, result, "uncertain COMMIT returns no hydration result")
	users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, f.owner.UserID)
	assert.Zero(t, users, "unknown COMMIT must release the local transaction slot")
	DB = original
	state := f.money(t)
	assert.Equal(t, 930, state.User.Quota)
	assert.Equal(t, 930, state.Keys[0].RemainQuota)
	assert.Equal(t, 70, state.User.UsedQuota)
	assert.Equal(t, 1, state.User.RequestCount)
	require.Len(t, state.Projection, 1)
	assert.Equal(t, BillingSettled, f.storedOwner(t).State)
	replay, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
	require.NoError(t, err)
	assert.Equal(t, BillingWalletRefundSettlement{}, replay)
	assert.Equal(t, state, f.money(t), "readback never duplicates the committed settlement")
	users, _, _ = selectedWalletGateCounts(&selectedWalletTransactions, f.owner.UserID)
	assert.Zero(t, users, "terminal replay must also release its local slot")
}
