package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLedgerRejectsMissingExecutionPlanBeforeSQL(t *testing.T) {
	result, err := applyLedgerToLockedUserPlanTx(nil, &User{Id: 7}, LedgerEntry{UserId: 7},
		"invalid-plan", ledgerOpDebit, nil, nil, nil)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
	assert.Nil(t, result)
}

func TestInitialWalletReservationRejectsUnboundInput(t *testing.T) {
	for _, mode := range []string{"missing_context", "canceled", "zero", "negative", "too_large", "disabled",
		"foreign_policy", "non_wallet", "missing_key", "missing_fingerprint", "missing_order", "paid_only_order",
		"reversed_order", "duplicate_order", "unknown_order", "staged_key_hold", "staged_state", "recovery_metadata"} {
		t.Run(mode, func(t *testing.T) {
			auth := BillingFinalization{RequestID: "initial-checked-input", UserID: 7, Source: "wallet", TokenID: 8,
				TokenFingerprint: BillingTokenFingerprint("synthetic-input-key")}
			policy := BillingAccountAdmissionPolicy{UserID: 7, Enabled: true, MaxPending: 2, MaxReservedQuota: 100, Revision: 1}
			order, target, ctx := []string{"reward", "paid"}, 20, t.Context()
			switch mode {
			case "missing_context":
				ctx = nil
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "zero":
				target = 0
			case "negative":
				target = -1
			case "too_large":
				target = common.MaxQuota + 1
			case "disabled":
				policy.Enabled = false
			case "foreign_policy":
				policy.UserID++
			case "non_wallet":
				auth.Source = "subscription"
			case "missing_key":
				auth.TokenID = 0
			case "missing_fingerprint":
				auth.TokenFingerprint = ""
			case "missing_order":
				order = nil
			case "paid_only_order":
				order = []string{"paid"}
			case "reversed_order":
				order = []string{"paid", "reward"}
			case "duplicate_order":
				order = []string{"reward", "reward", "paid"}
			case "unknown_order":
				order = []string{"other", "reward", "paid"}
			case "staged_key_hold":
				auth.TokenHeld = 7
			case "staged_state":
				auth.State = BillingHeld
			case "recovery_metadata":
				auth.SettlementRecovery = "untrusted-recovery"
			}
			result, err := ReserveInitialWalletWithAccountAdmission(ctx, auth, target, policy, order, false)
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			assert.Equal(t, BillingWalletInitialReservation{}, result)
		})
	}
}
