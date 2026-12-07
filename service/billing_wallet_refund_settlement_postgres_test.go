package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type measuredRefundCountingFunding struct {
	transactionalSettlementFunding
	called, hydrated int
}

func (f *measuredRefundCountingFunding) UsesHostBillingFinalization() bool { return true }

func (f *measuredRefundCountingFunding) SettleInTx(tx *gorm.DB, delta int) (moneyport.SettlementResult, error) {
	f.called++
	return f.transactionalSettlementFunding.SettleInTx(tx, delta)
}

func (f *measuredRefundCountingFunding) ApplySettlementResult(delta int, result moneyport.SettlementResult) {
	f.hydrated++
	f.transactionalSettlementFunding.ApplySettlementResult(delta, result)
}

func measuredRefundLiveSession(t *testing.T, requestID string) *BillingSession {
	t.Helper()
	session, _ := settlementDeadlineSession(t, requestID, true, BillingSourceWallet)
	owner := settlementDeadlineHeldReceipt(t, requestID)
	order := session.funding.(moneyport.SettlementPolicyReporter).SettlementAccountOrder()
	funding, proof, err := createAccountAdmissionWallet(moneyport.FactoryRequest{UserID: owner.UserID, RequestID: requestID,
		Amount: owner.PreConsumed, AccountOrder: order, BillingModel: session.relayInfo.GetBillingModelName()})
	require.NoError(t, err)
	funding.(transactionalReservationFunding).ApplyReservationResult(owner.PreConsumed, billingReservationResultFromReceipt(owner))
	session.funding = funding
	session.terminalReceipt = &owner
	session.accountAdmission = &billingAccountAdmissionSelection{
		fundingProof: proof, authorization: *session.billingIdentity,
		policy: model.BillingAccountAdmissionPolicy{UserID: owner.UserID, Enabled: true, MaxPending: 100, MaxReservedQuota: 10000, Revision: 1},
	}
	session.settlementRecovery = &model.BillingSettlementRecovery{Version: 1, AccountOrder: append([]string(nil), order...)}
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("request_id = ?", requestID).Delete(&model.BillingProjectionEvent{}).Error)
	})
	return session
}

func TestMeasuredWalletRefundServicePostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.ModelBonusEligibleAudit{}, &model.SubscriptionPlan{}))
	require.NoError(t, model.MigrateBillingProjection(t.Context(), model.DB))
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	t.Run("measured_original_owner_settles_after_key_revocation", func(t *testing.T) {
		s := measuredRefundLiveSession(t, "measured-service-original")
		s.accountAdmission.policy.Enabled = false
		s.accountAdmission.policy.Revision++
		require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", 93202).Update("status", common.TokenStatusDisabled).Error)
		require.NoError(t, s.Settle(70))
		assertSettlementBalances(t, 930, 930)
		assert.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 70}}, s.funding.(moneyport.FundingReceipt).Receipt())
		owner := lifecycleOwner(t, s.relayInfo.RequestId)
		assert.Equal(t, model.BillingSettled, owner.State)
		assert.Equal(t, 100, owner.SourceHeld, "original hold remains the immutable reconciliation basis")
		var user model.User
		require.NoError(t, model.DB.First(&user, 93201).Error)
		assert.Equal(t, 70, user.UsedQuota)
		assert.Equal(t, 1, user.RequestCount)
		require.NoError(t, s.Settle(70))
		assertSettlementBalances(t, 930, 930)
		var events []model.BillingProjectionEvent
		require.NoError(t, model.DB.Where("request_id = ?", owner.RequestID).Find(&events).Error)
		require.Len(t, events, 1)
		assert.EqualValues(t, 70, events[0].ActualQuota)
	})
	for _, kind := range []string{"wrapper", "proof", "order", "shares"} {
		t.Run("selection_"+kind+"_never_falls_back", func(t *testing.T) {
			s := measuredRefundLiveSession(t, "measured-service-reject-"+kind)
			var wrapper *measuredRefundCountingFunding
			switch kind {
			case "wrapper":
				wrapper = &measuredRefundCountingFunding{transactionalSettlementFunding: s.funding.(transactionalSettlementFunding)}
				s.funding = wrapper
			case "proof":
				s.accountAdmission.fundingProof = &moneyport.WalletAdmissionProof{}
			case "order":
				s.settlementRecovery.AccountOrder = []string{"paid", "reward"}
			case "shares":
				s.funding.(transactionalReservationFunding).ApplyReservationResult(100, moneyport.SettlementResult{
					ReceiptKnown: true, SourceHeld: 99, OutstandingShares: []moneyport.AccountShare{{Account: "paid", Amount: 99}},
				})
			}
			err := s.Settle(70)
			require.ErrorIs(t, err, model.ErrBillingAccountAdmissionUnavailable)
			assertSettlementBalances(t, 900, 900)
			assert.False(t, s.settled)
			assert.True(t, s.settlementUncertain)
			if wrapper != nil {
				assert.Zero(t, wrapper.called, "invalid composition must not reach the general source callback")
				assert.Zero(t, wrapper.hydrated)
			}
			owner := lifecycleOwner(t, s.relayInfo.RequestId)
			assert.Equal(t, model.BillingSettlementReview, owner.State)
			assert.Equal(t, 70, owner.ActualQuota)
			assert.Empty(t, owner.SettlementRecovery, "rejected local policy is not automatic recovery authority")
			var user model.User
			require.NoError(t, model.DB.First(&user, 93201).Error)
			assert.Zero(t, user.UsedQuota)
			assert.Zero(t, user.RequestCount)
			var events int64
			require.NoError(t, model.DB.Model(&model.BillingProjectionEvent{}).Where("request_id = ?", owner.RequestID).Count(&events).Error)
			assert.Zero(t, events)
		})
	}
}
