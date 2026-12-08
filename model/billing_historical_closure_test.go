package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"testing"
)

func historicalClosureFixture(t *testing.T, actual, paid int) BillingFinalization {
	t.Helper()
	historicalDebitFixture(t)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}, &BillingHistoricalResolution{}))
	t.Cleanup(func() {
		require.NoError(t, DB.Where("request_id LIKE ?", "closure-qa-%").Delete(&BillingFinalization{}).Error)
		require.NoError(t, DB.Where("request_id LIKE ?", "closure-qa-%").Delete(&BillingHistoricalResolution{}).Error)
	})

	require.NoError(t, DB.Where("request_id LIKE ?", "closure-qa-%").Delete(&BillingFinalization{}).Error)
	require.NoError(t, DB.Where("request_id LIKE ?", "closure-qa-%").Delete(&BillingHistoricalResolution{}).Error)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 910002).Updates(map[string]any{"quota": paid + 100, "quota_paid": paid + 100}).Error)
	r := BillingFinalization{RequestID: "closure-qa-owner", UserID: 910002, Source: "wallet", State: BillingSettlementReview, SourceHeld: 100, Paid: 100, PreConsumed: 100, ActualQuota: actual, CreatedAt: 1}
	_, err := DebitQuota(LedgerEntry{UserId: r.UserID, Delta: 100, Reason: LedgerReasonBillingPreConsume, ReferenceType: "relay", ReferenceId: r.RequestID, RequestId: r.RequestID, IdempotencyKey: "billing:preconsume:" + r.RequestID}, AccountPaid)
	require.NoError(t, err)
	require.NoError(t, DB.Create(&r).Error)
	return r
}
func closureQAPlan() BillingHistoricalClosurePlan {
	return BillingHistoricalClosurePlan{CaseID: "closure-qa", OperatorID: 910001, Cutoff: common.GetTimestamp()}
}
func TestHistoricalClosureEstimatedDifferenceAndReplay(t *testing.T) {
	owner := historicalClosureFixture(t, 170, 50)
	var result *BillingHistoricalResolution
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), nil)
		return err
	}))
	assert.Equal(t, 70, result.EstimatedAdditionalQuota)
	assert.Equal(t, 50, result.ChargedQuota)
	assert.Equal(t, 20, result.WaivedQuota)
	assert.Zero(t, getUserBalances(t, owner.UserID).Quota)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), nil)
		return err
	}))
	assert.Zero(t, getUserBalances(t, owner.UserID).Quota)
	var r BillingFinalization
	require.NoError(t, DB.First(&r, "request_id = ?", owner.RequestID).Error)
	assert.Equal(t, BillingOperatorClosed, r.State)
	assert.Equal(t, 170, r.ActualQuota)
	_, err := SettleBillingFinalization(t.Context(), owner, 170, func(*gorm.DB) error { t.Fatal("closed financial owner must never execute callback"); return nil })
	require.ErrorIs(t, err, ErrBillingFinalized)
	_, err = ApplyBillingRefund(t.Context(), owner.RequestID)
	require.ErrorIs(t, err, ErrBillingFinalized)
}
func TestHistoricalClosureFixedChargeAndUnknownNeverInventUsage(t *testing.T) {
	for _, fixed := range []bool{true, false} {
		t.Run(map[bool]string{true: "fixed", false: "unknown"}[fixed], func(t *testing.T) {
			owner := historicalClosureFixture(t, 200, 500)
			if !fixed {
				owner.State = BillingDeliveryUnknown
				require.NoError(t, DB.Model(&owner).Update("state", owner.State).Error)
			}
			var result *BillingHistoricalResolution
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				var err error
				result, err = resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), map[int]bool{owner.UserID: fixed})
				return err
			}))
			assert.Zero(t, result.ChargedQuota)
			assert.Equal(t, 500, getUserBalances(t, owner.UserID).Quota)
			assert.Contains(t, result.OriginalSnapshot, "closure-qa-owner")
		})
	}
}
func TestHistoricalClosureMissingEvidenceWaivesInsteadOfCharging(t *testing.T) {
	owner := historicalClosureFixture(t, 200, 500)
	require.NoError(t, DB.Model(&BalanceLedger{}).Where("request_id = ?", owner.RequestID).Update("reason", "invalid-proof").Error)
	var result *BillingHistoricalResolution
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), nil)
		return err
	}))
	assert.Zero(t, result.ChargedQuota)
	assert.Equal(t, "original_reservation_unconfirmed", result.SourceEvidence)
	assert.Equal(t, 500, getUserBalances(t, owner.UserID).Quota)
}
func TestHistoricalClosureVerifiedRefundAndRollback(t *testing.T) {
	owner := historicalClosureFixture(t, 70, 500)
	wire, err := common.Marshal(BillingSettlementRecovery{Version: 1, AccountOrder: []string{"paid"}})
	require.NoError(t, err)
	owner.SettlementRecovery = string(wire)
	require.NoError(t, DB.Model(&owner).Update("settlement_recovery", string(wire)).Error)
	var result *BillingHistoricalResolution
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), nil)
		return err
	}))
	assert.Equal(t, 30, result.RefundedQuota)
	assert.Equal(t, 530, getUserBalances(t, owner.UserID).Quota)
	// A conflicting immutable resolution must roll back the monetary operation.
	owner = historicalClosureFixture(t, 170, 500)
	require.NoError(t, DB.Create(&BillingHistoricalResolution{RequestID: owner.RequestID, UserID: owner.UserID, CaseID: "different", PriorState: owner.State, Decision: "fixture", SourceEvidence: "fixture", OriginalSnapshot: "{}", SnapshotSHA256: "fixture"}).Error)
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := resolveHistoricalBillingOwnerTx(tx, owner, closureQAPlan(), nil)
		return err
	}))
	assert.Equal(t, 500, getUserBalances(t, owner.UserID).Quota)
	var r BillingFinalization
	require.NoError(t, DB.First(&r, "request_id = ?", owner.RequestID).Error)
	assert.Equal(t, BillingSettlementReview, r.State)
}
