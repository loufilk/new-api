package model

import (
	"context"
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
)

func historicalDebitFixture(t *testing.T) HistoricalDebitManifest {
	t.Helper()
	setupLedgerTestState(t)
	require.NoError(t, DB.AutoMigrate(&AuditLog{}))
	require.NoError(t, DB.Exec("DELETE FROM audit_logs").Error)
	createLedgerTestUser(t, 910001, 0)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 910001).Update("role", common.RoleRootUser).Error)
	createLedgerTestUser(t, 910002, 1000)
	createLedgerTestUser(t, 910003, 0)
	return HistoricalDebitManifest{CaseID: "historical-qa", OperatorID: 910001, Currency: "USD", QuotaPerUnit: 500000, Meaning: "additional_manual_debit",
		Approvals: []HistoricalDebitApproval{{910002, "ledger-user-910002", 300, false}, {910003, "ledger-user-910003", 50, true}}}
}
func TestHistoricalDebitAtomicReplayAndConflict(t *testing.T) {
	m := historicalDebitFixture(t)
	r, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.NoError(t, err)
	require.Len(t, r, 2)
	assert.Equal(t, 700, getUserBalances(t, 910002).QuotaPaid)
	assert.Equal(t, -50, getUserBalances(t, 910003).QuotaPaid)
	var auditCount int64
	require.NoError(t, DB.Model(&AuditLog{}).Count(&auditCount).Error)
	assert.EqualValues(t, 1, auditCount)
	replay, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.NoError(t, err)
	assert.True(t, replay[0].Replayed)
	assert.True(t, replay[1].Replayed)
	assert.Equal(t, r[1].OperationID, replay[1].OperationID)
	m.Approvals[0].Quota++
	_, err = ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerIdempotencyConflict)
	assert.Equal(t, 700, getUserBalances(t, 910002).Quota)
}
func TestHistoricalDebitDebtPermissionAndRollback(t *testing.T) {
	m := historicalDebitFixture(t)
	m.Approvals[1].AllowNegativePaid = false
	_, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerInsufficientBalance)
	assert.Equal(t, 1000, getUserBalances(t, 910002).Quota)
	var n int64
	require.NoError(t, DB.Model(&BalanceLedgerOperation{}).Where("idempotency_key LIKE ?", "historical_manual_debit:%").Count(&n).Error)
	assert.Zero(t, n)
	m.Approvals[1].AllowNegativePaid = true
	m.Approvals[1].Username = "wrong-user"
	_, err = ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
	assert.Equal(t, 1000, getUserBalances(t, 910002).Quota)
}
func TestHistoricalDebitRepaymentPreservesOrdinaryGuards(t *testing.T) {
	m := historicalDebitFixture(t)
	_, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.NoError(t, err)
	_, err = CreditQuota(LedgerEntry{UserId: 910003, Account: AccountPaid, Delta: 20, Reason: LedgerReasonTopup, IdempotencyKey: "repay-20"})
	require.NoError(t, err)
	assert.Equal(t, -30, getUserBalances(t, 910003).Quota)
	_, err = DebitQuota(LedgerEntry{UserId: 910003, Delta: 1, Reason: LedgerReasonAdminSubtract, IdempotencyKey: "ordinary-no-debt"})
	require.ErrorIs(t, err, ErrLedgerInsufficientBalance)
	_, err = CreditQuota(LedgerEntry{UserId: 910003, Account: AccountPaid, Delta: 40, Reason: LedgerReasonTopup, IdempotencyKey: "repay-40"})
	require.NoError(t, err)
	assert.Equal(t, 10, getUserBalances(t, 910003).Quota)
	assertQuotaInvariant(t, getUserBalances(t, 910003))
}
func TestHistoricalDebitRoleAndBounds(t *testing.T) {
	m := historicalDebitFixture(t)
	m.OperatorID = 910002
	_, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrUserQuotaPermission)
	m.OperatorID = 910001
	m.Approvals[1].Quota = common.MaxWalletQuota
	_, err = ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
	m.Approvals[1].Quota = 0
	_, err = ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
	m.Approvals[1] = m.Approvals[0]
	_, err = ApplyApprovedHistoricalDebits(context.Background(), DB, m)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
}
func TestHistoricalDebitConcurrentReplay(t *testing.T) {
	m := historicalDebitFixture(t)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _, err := ApplyApprovedHistoricalDebits(context.Background(), DB, m); errs <- err })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 700, getUserBalances(t, 910002).Quota)
	assert.Equal(t, -50, getUserBalances(t, 910003).Quota)
	var n int64
	require.NoError(t, DB.Model(&BalanceLedgerOperation{}).Where("idempotency_key LIKE ?", "historical_manual_debit:%").Count(&n).Error)
	assert.EqualValues(t, 2, n)
}
