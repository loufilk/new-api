package model

import (
	"errors"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// SOURCE ONLY, UNRUN. Both tests rely on TestMain's explicit pre-DDL
// openLaneOuterCommitTestMainPool gate. Without that gate these bodies skip;
// the ordinary model TestMain is NOT a safe way to select a remote fixture.
func requireLedgerHeaderIdentityFixture(t *testing.T) {
	t.Helper()
	if os.Getenv(laneOuterCommitOptIn) != "isolated-real-commit" {
		t.Skip("requires fresh owned loopback PostgreSQL and explicit real-commit opt-in")
	}
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL))
	require.False(t, common.RedisEnabled)
}

func TestLedgerResultOriginalHeaderIdentityPostgres(t *testing.T) {
	requireLedgerHeaderIdentityFixture(t)
	// Preserve the evidence in the dedicated fresh fixture DB. No global table
	// cleanup and no paid-lane schema, seals or runtime capability are needed.
	user := User{Username: "header-id-fixture", AffCode: "header-id-fixture", Quota: 1000, QuotaPaid: 1000,
		Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	readHeader := func(entry LedgerEntry) BalanceLedgerOperation {
		t.Helper()
		var op BalanceLedgerOperation
		require.NoError(t, DB.Where("idempotency_key = ?", entry.IdempotencyKey).Take(&op).Error)
		return op
	}
	assertNoHeader := func(entry LedgerEntry) {
		t.Helper()
		var headers int64
		require.NoError(t, DB.Model(&BalanceLedgerOperation{}).Where("idempotency_key = ?", entry.IdempotencyKey).Count(&headers).Error)
		require.Zero(t, headers)
	}

	setSame := LedgerEntry{UserId: user.Id, Account: AccountPaid, Delta: 1000, Reason: LedgerReasonAdminOverride,
		ReferenceType: "user", ReferenceId: "header-id-fixture", IdempotencyKey: "fixture-header-empty"}
	fresh, err := OverrideQuota(setSame)
	require.NoError(t, err)
	require.NotNil(t, fresh)
	require.False(t, fresh.Replayed)
	require.Positive(t, fresh.OperationID)
	require.Empty(t, fresh.Rows)
	original := readHeader(setSame)
	require.Equal(t, original.Id, fresh.OperationID)
	require.Equal(t, original.TotalBefore, fresh.TotalBefore)
	require.Equal(t, original.TotalAfter, fresh.TotalAfter)
	require.Equal(t, 1000, fresh.TotalBefore)
	require.Equal(t, 1000, fresh.TotalAfter)
	var details int64
	require.NoError(t, DB.Model(&BalanceLedger{}).Where("operation_id = ?", original.Id).Count(&details).Error)
	require.Zero(t, details)
	wire, err := common.Marshal(fresh)
	require.NoError(t, err)
	withoutIdentity := *fresh
	withoutIdentity.OperationID = 0
	withoutWire, err := common.Marshal(&withoutIdentity)
	require.NoError(t, err)
	require.Equal(t, withoutWire, wire, "internal ID must not change JSON")

	noWrite := LedgerEntry{UserId: user.Id, Account: AccountPaid, Reason: "fixture", IdempotencyKey: "fixture-header-absent"}
	zero, err := CreditQuota(noWrite)
	require.NoError(t, err)
	require.Equal(t, &LedgerResult{}, zero)
	assertNoHeader(noWrite)

	// Positive debit has details and still names its own header, not a detail ID.
	request := "fixture-header-request"
	debit := LedgerEntry{UserId: user.Id, Delta: 10, Reason: LedgerReasonBillingPreConsume,
		ReferenceType: "relay", ReferenceId: request, RequestId: request, IdempotencyKey: "billing:preconsume:" + request}
	moved, err := DebitQuota(debit)
	require.NoError(t, err)
	require.NotNil(t, moved)
	require.Len(t, moved.Rows, 1)
	require.Equal(t, readHeader(debit).Id, moved.OperationID)
	require.Equal(t, moved.Rows[0].OperationId, moved.OperationID)
	require.NotEqual(t, fresh.OperationID, moved.OperationID)
	require.Equal(t, 990, moved.TotalAfter)

	// Replay occurs before re-planning against the now different balance.
	replayed, err := OverrideQuota(setSame)
	require.NoError(t, err)
	require.NotNil(t, replayed)
	require.True(t, replayed.Replayed)
	require.Empty(t, replayed.Rows)
	require.Equal(t, fresh.OperationID, replayed.OperationID)
	require.Equal(t, fresh.TotalAfter, replayed.TotalAfter)
	var current User
	require.NoError(t, DB.First(&current, user.Id).Error)
	require.Equal(t, 990, current.QuotaPaid)
	badEntry := setSame
	badEntry.Delta++
	bad, err := OverrideQuota(badEntry)
	require.ErrorIs(t, err, ErrLedgerIdempotencyConflict)
	require.Nil(t, bad)

	// A full failure refund with no outstanding amount has a legacy synthetic
	// Replayed result but no header. Exhaust the hold by settlement credit first.
	settle := LedgerEntry{UserId: user.Id, Reason: LedgerReasonBillingSettle, ReferenceType: "relay",
		ReferenceId: request, RequestId: request, IdempotencyKey: "billing:settle_refund:" + request + ":10"}
	var settledID int
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		r, left, err := CreditWalletRefundTx(tx, settle, 10)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.False(t, r.Replayed)
		require.Positive(t, r.OperationID)
		require.Empty(t, left)
		settledID = r.OperationID
		return nil
	}))
	require.Equal(t, readHeader(settle).Id, settledID)
	fullRefund := settle
	fullRefund.Reason = LedgerReasonBillingRefund
	fullRefund.IdempotencyKey = "billing:refund:" + request
	for _, tc := range []struct {
		entry          LedgerEntry
		amount, wantID int
	}{{settle, 10, settledID}, {fullRefund, 0, 0}} {
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
			r, left, err := CreditWalletRefundTx(tx, tc.entry, tc.amount)
			require.NoError(t, err)
			require.NotNil(t, r)
			require.True(t, r.Replayed)
			require.Empty(t, left)
			require.Equal(t, tc.wantID, r.OperationID)
			return nil
		}))
	}
	assertNoHeader(fullRefund)

	// A caller-managed Tx can observe a positive local ID and still roll back.
	rolledBack := setSame
	rolledBack.IdempotencyKey = "fixture-header-rolled-back"
	abort := errors.New("fixture outer transaction aborted")
	err = DB.Transaction(func(tx *gorm.DB) error {
		prepared, err := OverrideQuotaTx(tx, rolledBack)
		require.NoError(t, err)
		require.NotNil(t, prepared)
		require.Positive(t, prepared.OperationID)
		require.Empty(t, prepared.Rows)
		return abort
	})
	require.ErrorIs(t, err, abort)
	assertNoHeader(rolledBack)
}

func TestLedgerResultHeaderIdentityCommitACKLossPostgres(t *testing.T) {
	requireLedgerHeaderIdentityFixture(t)
	reader := DB
	user := User{Username: "header-ack-fixture", AffCode: "header-ack-fixture", Quota: 1000, QuotaPaid: 1000,
		Status: common.UserStatusEnabled}
	require.NoError(t, reader.Create(&user).Error)
	sqlDB, err := reader.DB()
	require.NoError(t, err)
	conn, err := sqlDB.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	// Existing wrapper performs real PostgreSQL COMMIT, then drops its ACK at
	// the application boundary. The pinned writer is not the readback session.
	pool := &laneCommitFaultPool{Conn: conn}
	writer, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)
	entry := LedgerEntry{UserId: user.Id, Account: AccountPaid, Delta: 1000, Reason: LedgerReasonAdminOverride,
		IdempotencyKey: "fixture-header-lost-ack"}
	result, err := func() (*LedgerResult, error) {
		DB = writer.WithContext(t.Context())
		defer func() { DB = reader }()
		pool.mode = "lose_ack_after_commit"
		return OverrideQuota(entry)
	}()
	require.ErrorIs(t, err, errLaneFixtureCommitACK)
	require.Nil(t, result, "ambiguous result must not expose a prepared ID")
	require.Equal(t, 1, pool.commits)
	require.True(t, pool.lastCommitApplied)
	var op BalanceLedgerOperation
	require.NoError(t, reader.Where("idempotency_key = ?", entry.IdempotencyKey).Take(&op).Error)
	got, err := OverrideQuota(entry)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.True(t, got.Replayed)
	require.Equal(t, op.Id, got.OperationID)
	require.Empty(t, got.Rows)
}
