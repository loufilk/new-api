package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type measuredRefundWrappedSource struct{ FundingSource }

func measuredRefundServiceFixture(t *testing.T) (*BillingSession, model.BillingFinalization) {
	t.Helper()
	c, info, policy := accountAdmissionServiceFixture()
	selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
	require.NoError(t, err)
	request, err := selection.walletFactoryRequest([]string{"reward", "paid"})
	require.NoError(t, err)
	funding, proof, err := createAccountAdmissionWallet(request)
	require.NoError(t, err)
	selection.fundingProof = proof
	pin := selection.authorization
	held := pin
	held.PreConsumed, held.SourceHeld, held.TokenHeld, held.Paid = 20, 20, 20, 20
	held.State = model.BillingHeld
	funding.(transactionalReservationFunding).ApplyReservationResult(20, billingReservationResultFromReceipt(held))
	session := &BillingSession{
		relayInfo: info, funding: funding, billingIdentity: &pin, accountAdmission: selection,
		preConsumedQuota: 20, tokenConsumed: 20, terminalReceipt: &held,
		settlementRecovery: &model.BillingSettlementRecovery{Version: 1, AccountOrder: []string{"reward", "paid"}},
	}
	return session, held
}

func TestMeasuredWalletRefundRequiresOriginalCompositionAndReceipt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *BillingSession, *model.BillingFinalization)
	}{
		{"missing_proof", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.accountAdmission.fundingProof = nil
		}},
		{"zero_proof", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.accountAdmission.fundingProof = &moneyport.WalletAdmissionProof{}
		}},
		{"reconstructed_native_object", func(t *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			request, err := s.accountAdmission.walletFactoryRequest([]string{"reward", "paid"})
			require.NoError(t, err)
			s.funding, err = createFundingSource(BillingSourceWallet, request)
			require.NoError(t, err)
		}},
		{"custom_wrapper", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.funding = &measuredRefundWrappedSource{FundingSource: s.funding}
		}},
		{"different_recovery_order", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.settlementRecovery.AccountOrder = []string{"paid", "reward"}
		}},
		{"missing_measured_policy", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.settlementRecovery = nil
		}},
		{"local_receipt_replaced", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.funding.(transactionalReservationFunding).ApplyReservationResult(20, moneyport.SettlementResult{
				ReceiptKnown: true, SourceHeld: 19, OutstandingShares: []moneyport.AccountShare{{Account: "paid", Amount: 19}},
			})
		}},
		{"foreign_request", func(_ *testing.T, _ *BillingSession, held *model.BillingFinalization) {
			held.RequestID += "-different"
		}},
		{"foreign_key", func(_ *testing.T, _ *BillingSession, held *model.BillingFinalization) {
			held.TokenFingerprint = model.BillingTokenFingerprint("synthetic-replacement")
		}},
		{"unrelated_original_identity", func(_ *testing.T, s *BillingSession, _ *model.BillingFinalization) {
			s.billingIdentity.UserID++
		}},
		{"unequal_original_key_hold", func(_ *testing.T, _ *BillingSession, held *model.BillingFinalization) {
			held.TokenHeld--
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, held := measuredRefundServiceFixture(t)
			require.NoError(t, s.validateMeasuredWalletRefund(held))
			tc.mutate(t, s, &held)
			require.ErrorIs(t, s.validateMeasuredWalletRefund(held), model.ErrBillingAccountAdmissionUnavailable)
		})
	}
	t.Run("later_admission_revocation_does_not_revoke_measured_work", func(t *testing.T) {
		s, held := measuredRefundServiceFixture(t)
		s.accountAdmission.policy.Enabled = false
		s.accountAdmission.policy.Revision++
		s.relayInfo.TokenId++
		s.relayInfo.TokenKey = "synthetic-later-request-key"
		// Settlement uses the original durable owner and funding composition,
		// not current admission or mutable RelayInfo credential fields.
		require.NoError(t, s.validateMeasuredWalletRefund(held))
		assert.Equal(t, held.TokenID, s.accountAdmission.authorization.TokenID)
	})
}

func TestMeasuredWalletRefundResultRequiresAcknowledgedApplication(t *testing.T) {
	prepared := model.BillingWalletRefundSettlement{
		Ledger:      &model.LedgerResult{TotalAfter: 993, Rows: []model.BalanceLedger{{Account: "paid", Delta: 13}}},
		Outstanding: []model.LedgerShare{{Account: model.AccountPaid, Amount: 7}},
	}
	assert.Equal(t, moneyport.SettlementResult{}, measuredWalletRefundResult(prepared))
	prepared.Applied = true
	result := measuredWalletRefundResult(prepared)
	assert.True(t, result.ReceiptKnown)
	assert.Equal(t, 993, result.TotalAfter)
	assert.Equal(t, 7, result.SourceHeld)
	assert.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 13}}, result.CreditShares)
	assert.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 7}}, result.OutstandingShares)
	prepared.Outstanding[0].Amount = 99
	assert.Equal(t, 7, result.OutstandingShares[0].Amount, "post-commit hydration owns its result slices")
}
