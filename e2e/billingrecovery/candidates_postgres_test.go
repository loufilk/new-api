package billingrecovery

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingRecoveryCandidateLimitsBeforeRead(t *testing.T) {
	previous := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = previous })
	for _, limit := range []int{-1, 0, 101} {
		ids, err := model.GetReadyBillingRefundIDs(t.Context(), limit)
		require.EqualError(t, err, "invalid billing refund batch size")
		assert.Nil(t, ids)
	}
	for _, limit := range []int{-1, 0, 129} {
		ids, err := model.GetReadyBillingSettlementIDs(t.Context(), limit)
		require.EqualError(t, err, "invalid billing settlement recovery page size")
		assert.Nil(t, ids)
	}
}

// This package imports model as a library; its TestMain never runs here.
func TestBillingRecoveryCandidatePostgresParity(t *testing.T) {
	db := recoveryCandidateFixture(t)
	refundIDs, err := model.GetReadyBillingRefundIDs(t.Context(), 1)
	require.NoError(t, err)
	assert.Empty(t, refundIDs)
	settlementIDs, err := model.GetReadyBillingSettlementIDs(t.Context(), 1)
	require.NoError(t, err)
	assert.Empty(t, settlementIDs)

	now := common.GetTimestamp()
	evidence := `{"version":1,"account_order":["paid"],"channel_id":0,"log_expected":false}`
	fixtures := []model.BillingFinalization{
		{RequestID: "refund-zero", State: model.BillingRefundReady},
		{RequestID: "refund-b", State: model.BillingRefundReady, NextRetryAt: now - 60},
		{RequestID: "refund-a", State: model.BillingRefundReady, NextRetryAt: now - 60},
		{RequestID: "refund-future", State: model.BillingRefundReady, NextRetryAt: now + 86400},
		{RequestID: "refund-legacy", State: model.BillingRefundPending},
		{RequestID: "refund-manual", State: model.BillingRefundReview},
		{RequestID: "settlement-b", State: model.BillingSettlementReview, NextRetryAt: now - 60, SettlementRecovery: evidence},
		{RequestID: "settlement-a", State: model.BillingSettlementReview, NextRetryAt: now - 60, SettlementRecovery: evidence, Attempts: model.BillingSettlementRecoveryMaxAttempts - 1},
		{RequestID: "settlement-earlier", State: model.BillingSettlementReview, NextRetryAt: now - 120, SettlementRecovery: evidence},
		{RequestID: "settlement-zero", State: model.BillingSettlementReview, SettlementRecovery: evidence},
		{RequestID: "settlement-future", State: model.BillingSettlementReview, NextRetryAt: now + 86400, SettlementRecovery: evidence},
		{RequestID: "settlement-exhausted", State: model.BillingSettlementReview, NextRetryAt: now - 60, SettlementRecovery: evidence, Attempts: model.BillingSettlementRecoveryMaxAttempts},
		{RequestID: "settlement-no-evidence", State: model.BillingSettlementReview, NextRetryAt: now - 60},
		{RequestID: "held", State: model.BillingHeld, NextRetryAt: now - 60, SettlementRecovery: evidence},
		{RequestID: "unknown", State: model.BillingDeliveryUnknown, NextRetryAt: now - 60, SettlementRecovery: evidence},
		{RequestID: "settled", State: model.BillingSettled, NextRetryAt: now - 60, SettlementRecovery: evidence},
		{RequestID: "refunded", State: model.BillingRefunded, NextRetryAt: now - 60},
		{RequestID: "task-owned", State: model.BillingTaskOwned, NextRetryAt: now - 60},
	}
	for i := range fixtures {
		fixtures[i].UserID, fixtures[i].Source = 1, "wallet"
	}
	require.NoError(t, db.Create(&fixtures).Error)
	var before []model.BillingFinalization
	require.NoError(t, db.Order("request_id").Find(&before).Error)

	for _, test := range []struct {
		name     string
		ids      func(context.Context, int) ([]string, error)
		full     func(context.Context, int) ([]model.BillingFinalization, error)
		expected []string
		maximum  int
	}{
		{"refund", model.GetReadyBillingRefundIDs, model.GetReadyBillingRefunds, []string{"refund-zero", "refund-a", "refund-b"}, 100},
		{"settlement", model.GetReadyBillingSettlementIDs, model.GetReadyBillingSettlements, []string{"settlement-earlier", "settlement-a", "settlement-b"}, 128},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, limit := range []int{1, 2, test.maximum} {
				t.Run(fmt.Sprint(limit), func(t *testing.T) {
					ids, err := test.ids(t.Context(), limit)
					require.NoError(t, err)
					assert.Equal(t, test.expected[:min(limit, len(test.expected))], ids)
					rows, err := test.full(t.Context(), limit)
					require.NoError(t, err)
					var originalIDs []string
					for _, row := range rows {
						originalIDs = append(originalIDs, row.RequestID)
					}
					assert.Equal(t, originalIDs, ids, "same queue eligibility, tie ordering and page boundary")
				})
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := test.ids(ctx, 1)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
	var after []model.BillingFinalization
	require.NoError(t, db.Order("request_id").Find(&after).Error)
	assert.Equal(t, before, after, "candidate reads cannot claim, schedule or mutate financial evidence")

	t.Run("stale-settlement-ID-does-not-authorize-recovery", func(t *testing.T) {
		ids, err := model.GetReadyBillingSettlementIDs(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, []string{"settlement-earlier"}, ids)
		require.NoError(t, db.Model(&model.BillingFinalization{}).Where("request_id = ?", ids[0]).Update("state", model.BillingSettled).Error)
		var terminal model.BillingFinalization
		require.NoError(t, db.First(&terminal, "request_id = ?", ids[0]).Error)
		claimed, err := model.ClaimBillingSettlementRecovery(t.Context(), ids[0])
		require.NoError(t, err)
		assert.Nil(t, claimed)
		var unchanged model.BillingFinalization
		require.NoError(t, db.First(&unchanged, "request_id = ?", ids[0]).Error)
		assert.Equal(t, terminal, unchanged, "stale queue read must not reopen terminal ownership or move its lease")
	})
	t.Run("selected-ID-reloads-original-evidence", func(t *testing.T) {
		ids, err := model.GetReadyBillingSettlementIDs(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, []string{"settlement-a"}, ids)
		var original model.BillingFinalization
		require.NoError(t, db.First(&original, "request_id = ?", ids[0]).Error)
		claimed, err := model.ClaimBillingSettlementRecovery(t.Context(), ids[0])
		require.NoError(t, err)
		require.NotNil(t, claimed)
		expected := original
		expected.NextRetryAt, expected.UpdatedAt = claimed.NextRetryAt, claimed.UpdatedAt
		assert.Equal(t, expected, *claimed, "authoritative claim must reload evidence omitted from the scheduling hint")
		var scheduled model.BillingFinalization
		require.NoError(t, db.First(&scheduled, "request_id = ?", ids[0]).Error)
		assert.Greater(t, scheduled.NextRetryAt, now)
		assert.Equal(t, original.Attempts, scheduled.Attempts)
		assert.Equal(t, original.SettlementRecovery, scheduled.SettlementRecovery)
	})
	t.Run("stale-refund-ID-does-not-authorize-refund", func(t *testing.T) {
		ids, err := model.GetReadyBillingRefundIDs(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, []string{"refund-zero"}, ids)
		require.NoError(t, db.Model(&model.BillingFinalization{}).Where("request_id = ?", ids[0]).Update("state", model.BillingDeliveryUnknown).Error)
		var unknown model.BillingFinalization
		require.NoError(t, db.First(&unknown, "request_id = ?", ids[0]).Error)
		applied, err := model.ApplyBillingRefund(t.Context(), ids[0])
		require.ErrorIs(t, err, model.ErrBillingFinalized)
		assert.False(t, applied)
		var unchanged model.BillingFinalization
		require.NoError(t, db.First(&unchanged, "request_id = ?", ids[0]).Error)
		assert.Equal(t, unknown, unchanged)
	})
}
