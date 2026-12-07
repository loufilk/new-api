package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unsentRefundSQLSession(t *testing.T, requestID string) *BillingSession {
	t.Helper()
	// The original helper performs an acknowledged real PG wallet+Key hold.
	// The actual selected constructor and native sender are exercised by the
	// PGHTTP final-wire timeout case; here bind its private service proof only.
	s, _ := settlementDeadlineSession(t, requestID, true, BillingSourceWallet)
	held := settlementDeadlineHeldReceipt(t, requestID)
	order := s.funding.(moneyport.SettlementPolicyReporter).SettlementAccountOrder()
	funding, proof, err := createAccountAdmissionWallet(moneyport.FactoryRequest{UserID: held.UserID, RequestID: requestID,
		Amount: held.PreConsumed, AccountOrder: order, BillingModel: s.relayInfo.GetBillingModelName()})
	require.NoError(t, err)
	funding.(transactionalReservationFunding).ApplyReservationResult(held.PreConsumed, billingReservationResultFromReceipt(held))
	s.funding, s.terminalReceipt = funding, &held
	s.accountAdmission = &billingAccountAdmissionSelection{authorization: *s.billingIdentity,
		fundingProof: proof, initialAcknowledgedOwner: s, billingModel: s.relayInfo.GetBillingModelName(),
		tokenUnlimited: s.relayInfo.TokenUnlimited,
		policy:         model.BillingAccountAdmissionPolicy{UserID: held.UserID, Enabled: true, MaxPending: 100, MaxReservedQuota: 10000, Revision: 1}}
	s.relayInfo.Billing = s
	s.reservationUncertain = true
	require.True(t, s.canRefundUnsentAccountAdmissionReservation())
	return s
}

func TestUnsentReservationRefundServicePostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.ModelBonusEligibleAudit{}, &model.SubscriptionPlan{}))
	t.Run("copied_session_rebinding_cannot_admit_or_hydrate", func(t *testing.T) {
		original := unsentRefundSQLSession(t, "unsent-refund-copied")
		copyOfSession := &BillingSession{relayInfo: original.relayInfo, funding: original.funding, billingIdentity: original.billingIdentity,
			accountAdmission: original.accountAdmission, terminalReceipt: original.terminalReceipt,
			preConsumedQuota: original.preConsumedQuota, tokenConsumed: original.tokenConsumed, reservationUncertain: true}
		original.relayInfo.Billing = copyOfSession
		before, held := captureLifecycleAccounting(t), lifecycleOwner(t, original.relayInfo.RequestId)
		copyOfSession.Refund(testGinContext(t))
		require.False(t, copyOfSession.refunded)
		require.True(t, copyOfSession.reservationUncertain)
		require.True(t, copyOfSession.settlementUncertain)
		require.Equal(t, before, captureLifecycleAccounting(t))
		require.Equal(t, held, lifecycleOwner(t, held.RequestID))
		require.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 100}}, original.funding.(moneyport.FundingReceipt).Receipt())
	})
	t.Run("measured_zero_blocks_even_when_its_intent_was_not_persisted", func(t *testing.T) {
		s := unsentRefundSQLSession(t, "unsent-refund-measured-zero")
		actual := 0
		s.settlementIntent = &actual
		before, held := captureLifecycleAccounting(t), lifecycleOwner(t, s.relayInfo.RequestId)
		s.Refund(testGinContext(t))
		require.False(t, s.refunded)
		require.True(t, s.reservationUncertain)
		require.Equal(t, before, captureLifecycleAccounting(t))
		require.Equal(t, held, lifecycleOwner(t, held.RequestID))
	})
	t.Run("intent_unknown_ack_keeps_local_state_and_worker_recovers_exact_owner", func(t *testing.T) {
		s := unsentRefundSQLSession(t, "unsent-refund-ack")
		before, held := captureLifecycleAccounting(t), lifecycleOwner(t, s.relayInfo.RequestId)
		initialReservationCommitLoss(t, 1)
		s.Refund(testGinContext(t))
		require.False(t, s.refunded, "an unknown COMMIT cannot acknowledge durable intent locally")
		require.True(t, s.reservationUncertain)
		require.True(t, s.settlementUncertain)
		ready := lifecycleOwner(t, held.RequestID)
		require.Equal(t, model.BillingRefundReady, ready.State)
		require.Equal(t, held.SourceHeld, ready.SourceHeld)
		require.Equal(t, held.TokenHeld, ready.TokenHeld)
		require.Len(t, before.Owners, 1)
		require.GreaterOrEqual(t, ready.UpdatedAt, before.Owners[0].UpdatedAt)
		before.Owners[0].State, before.Owners[0].UpdatedAt = ready.State, ready.UpdatedAt
		require.Equal(t, before, captureLifecycleAccounting(t), "intent changes only the owner state and update time")
		require.Equal(t, held, *s.terminalReceipt, "neither unknown intent nor worker accounting hydrates this stale session")
		require.Equal(t, 100, s.preConsumedQuota)
		require.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 100}}, s.funding.(moneyport.FundingReceipt).Receipt())
		applied, err := model.ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.True(t, applied)
		after := captureLifecycleAccounting(t)
		require.Equal(t, model.BillingRefunded, lifecycleOwner(t, held.RequestID).State)
		s.Refund(testGinContext(t))
		require.True(t, s.refunded, "the same original owner may later acknowledge its completed refund")
		require.False(t, s.reservationUncertain)
		require.False(t, s.settlementUncertain)
		assert.Equal(t, after, captureLifecycleAccounting(t), "replay never refunds twice")
	})
}
