package service

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/pkg/walletport"
)

// Only an already proved original built-in wallet may select the fixed model
// body. The policy order comes from that exact object, not current model config.
func (s *BillingSession) reserveInitialWalletWithAccountAdmission(ctx context.Context, target int) (model.BillingFinalization, model.BillingReservationAttempt, int, error) {
	if s.accountAdmission == nil || target != s.accountAdmission.quote {
		return model.BillingFinalization{}, model.BillingReservationAttempt{}, 0, model.ErrBillingAccountAdmissionUnavailable
	}
	if err := s.validateBillingAccountAdmissionSelection(); err != nil {
		return model.BillingFinalization{}, model.BillingReservationAttempt{}, 0, err
	}
	policy, ok := s.funding.(moneyport.SettlementPolicyReporter)
	if !ok {
		return model.BillingFinalization{}, model.BillingReservationAttempt{}, 0, model.ErrBillingAccountAdmissionUnavailable
	}
	request, err := s.accountAdmission.walletFactoryRequest(policy.SettlementAccountOrder())
	if err != nil {
		return model.BillingFinalization{}, model.BillingReservationAttempt{}, 0, err
	}
	result, err := model.ReserveInitialWalletWithAccountAdmission(ctx, s.accountAdmission.authorization, target,
		s.accountAdmission.policy, request.AccountOrder, s.accountAdmission.tokenUnlimited)
	// Preserve the exact built-in wallet's balance error contract. SQL/context
	// errors and uncertain COMMITs never become an insufficient-balance result.
	if errors.Is(err, model.ErrLedgerInsufficientBalance) {
		if request.AccountOrder[0] == walletport.AccountBonus {
			err = moneyport.ErrWalletInsufficientBalance
		} else {
			err = moneyport.ErrBonusFundingNotSupported
		}
	}
	var quotaBefore int
	if err == nil && result.Attempt.Applied && result.Attempt.FreshInitialPrepared {
		quotaBefore, err = accountAdmissionInitialQuotaBefore(moneyport.SettlementResult{
			ReceiptKnown: true, SourceHeld: result.Receipt.SourceHeld, TotalAfter: result.TotalAfter,
		}, target)
	}
	return result.Receipt, result.Attempt, quotaBefore, err
}
