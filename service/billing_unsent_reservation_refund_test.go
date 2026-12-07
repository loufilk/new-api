package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unsentRefundOwnedSession(t *testing.T) *BillingSession {
	t.Helper()
	c, info, policy := accountAdmissionServiceFixture()
	selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
	require.NoError(t, err)
	request, err := selection.walletFactoryRequest([]string{"reward", "paid"})
	require.NoError(t, err)
	funding, proof, err := createAccountAdmissionWallet(request)
	require.NoError(t, err)
	selection.fundingProof = proof
	original := selection.authorization
	held := original
	held.State, held.PreConsumed, held.SourceHeld, held.TokenHeld, held.Paid = model.BillingHeld, 20, 20, 20, 20
	session := &BillingSession{relayInfo: info, funding: funding, billingIdentity: &original, accountAdmission: selection,
		terminalReceipt: &held, preConsumedQuota: 20, tokenConsumed: 20, reservationUncertain: true}
	selection.initialAcknowledgedOwner = session
	info.Billing = session
	return session
}

func TestUnsentRefundRequiresOriginalAcknowledgedSession(t *testing.T) {
	for _, mode := range []string{"missing_initial_ack", "copy_rebound", "no_live_binding", "missing_owner", "changed_owner",
		"changed_key", "missing_composition_proof", "dispatched", "headers_received", "task_owned", "measured_zero", "already_refunded"} {
		t.Run(mode, func(t *testing.T) {
			s := unsentRefundOwnedSession(t)
			require.True(t, s.canRefundUnsentAccountAdmissionReservation())
			switch mode {
			case "missing_initial_ack":
				s.accountAdmission.initialAcknowledgedOwner = nil
			case "copy_rebound":
				// Copy every authority-bearing field without copying sync.Mutex.
				// Rebinding the public interface must not migrate the private ACK.
				s = &BillingSession{relayInfo: s.relayInfo, funding: s.funding, billingIdentity: s.billingIdentity,
					accountAdmission: s.accountAdmission, terminalReceipt: s.terminalReceipt,
					preConsumedQuota: s.preConsumedQuota, tokenConsumed: s.tokenConsumed, reservationUncertain: true}
				s.relayInfo.Billing = s
			case "no_live_binding":
				s.relayInfo.Billing = nil
			case "missing_owner":
				s.terminalReceipt = nil
			case "changed_owner":
				s.terminalReceipt.RequestID += "-other"
			case "changed_key":
				s.relayInfo.TokenKey = "synthetic-replacement-key"
			case "missing_composition_proof":
				s.accountAdmission.fundingProof = &moneyport.WalletAdmissionProof{}
			case "dispatched":
				s.accountAdmission.dispatchConsumed = true
			case "headers_received":
				s.accountAdmission.dispatchConsumed = true
				s.accountAdmission.dispatchTrace = &billingAccountAdmissionDispatchTrace{ResponseReceived: true}
			case "task_owned":
				s.taskOwned = true
			case "measured_zero":
				actual := 0
				s.settlementIntent = &actual
			case "already_refunded":
				s.refunded = true
			}
			assert.False(t, s.canRefundUnsentAccountAdmissionReservation(), "only the original undispatched acknowledged session may skip financial readback")
		})
	}
}
