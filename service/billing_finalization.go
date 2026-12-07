package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"gorm.io/gorm"
)

func (s *BillingSession) durableTerminalSource() bool {
	capability, ok := s.funding.(moneyport.HostBillingFinalizationSource)
	return ok && capability.UsesHostBillingFinalization() && (s.funding.Source() == BillingSourceWallet || s.funding.Source() == BillingSourceSubscription)
}

// Authorization identity is captured before preconsume. The lazy initialization
// supports internal, manually constructed sessions; it never reads a replacement
// credential from the database. RelayInfo is not a source of later mutations.
func (s *BillingSession) captureBillingIdentity() {
	if s.billingIdentity != nil || s.relayInfo == nil {
		return
	}
	info := s.relayInfo
	r := model.BillingFinalization{RequestID: info.RequestId, UserID: info.UserId, Source: s.funding.Source()}
	if !info.IsPlayground && info.TokenId > 0 {
		r.TokenID = info.TokenId
		r.TokenFingerprint = model.BillingTokenFingerprint(info.TokenKey)
	}
	s.billingIdentity = &r
}

func (s *BillingSession) terminalReceiptLocked() (model.BillingFinalization, error) {
	if s.terminalReceipt != nil {
		return *s.terminalReceipt, nil
	}
	s.captureBillingIdentity()
	if s.billingIdentity == nil {
		return model.BillingFinalization{}, errors.New("missing billing authorization identity")
	}
	r := *s.billingIdentity
	if s.relayInfo.RequestId != r.RequestID || s.relayInfo.UserId != r.UserID || s.funding.Source() != r.Source {
		return r, errors.New("billing session identity changed")
	}
	r.PreConsumed = s.preConsumedQuota
	if r.TokenID > 0 {
		r.TokenHeld = s.tokenConsumed
	}
	if r.Source == BillingSourceWallet {
		for _, share := range s.Receipt() {
			if share.Amount < 0 {
				return r, errors.New("invalid wallet held receipt")
			}
			switch model.LedgerAccount(share.Account) {
			case model.AccountPaid:
				r.Paid += share.Amount
			case model.AccountBonus:
				r.Bonus += share.Amount
			case model.AccountReward:
				r.Reward += share.Amount
			default:
				return r, errors.New("unknown wallet held account")
			}
		}
		r.SourceHeld = r.Paid + r.Bonus + r.Reward
	} else if sub, ok := s.funding.(*SubscriptionFunding); ok {
		identity := sub.BillingIdentity()
		r.SubscriptionID, r.SubscriptionPeriod = identity.SubscriptionID, identity.QuotaPeriod
		r.SourceHeld = int(sub.preConsumed) + sub.reserveDelta
	} else {
		return r, errors.New("unsupported durable billing funding")
	}
	s.terminalReceipt = &r
	return r, nil
}

func (s *BillingSession) settleDurableLocked(actual int) error {
	_, err := s.settleDurableWithAccountingLocked(actual, nil)
	return err
}

// accounting participates in the same source/token/terminal-owner transaction.
// It is never called for an already committed settlement replay.
func (s *BillingSession) settleDurableWithAccountingLocked(actual int, accounting func(*gorm.DB) error) (bool, error) {
	if s.refunded || s.taskOwned {
		return false, model.ErrBillingFinalized
	}
	if actual < 0 || actual > common.MaxQuota {
		return false, errors.New("invalid billing actual quota")
	}
	if s.settlementIntent != nil && *s.settlementIntent != actual {
		return false, errors.New("billing settlement replay amount mismatch")
	}
	// Freeze locally before any SQL. Even if the durable intent write fails or
	// its COMMIT acknowledgement is lost, a later failure defer cannot refund
	// already observed work. This flag alone is NOT durable recovery evidence.
	s.settlementIntent = &actual
	receipt, err := s.terminalReceiptLocked()
	if err != nil {
		return false, err
	}
	funding, ok := s.funding.(transactionalSettlementFunding)
	if !ok {
		return false, fmt.Errorf("funding source %T does not support transactional settlement", s.funding)
	}
	delta := actual - s.preConsumedQuota
	var result moneyport.SettlementResult
	// Settlement survives a disconnected client, but its SQL waits and precommit
	// Redis fence share one finite cooperative budget while the session is locked.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	apply := func(tx *gorm.DB) error {
		// Wallet delta zero has no money operation.
		if delta != 0 || receipt.Source == BillingSourceSubscription {
			var err error
			result, err = funding.SettleInTx(tx, delta)
			if err != nil {
				return err
			}
			if result.Replayed {
				return errors.New("source settlement exists without atomic terminal owner")
			}
		}
		if err := model.ApplyBillingTokenDeltaTx(tx, &receipt, -delta); err != nil {
			return err
		}
		if s.settlementRecovery != nil {
			return model.ApplyTaskUsageDeltaTx(tx, receipt.UserID, s.settlementRecovery.ChannelID, actual, 1)
		}
		if s.realtime != nil && s.realtime.observed {
			count := 0
			if s.realtime.usage.TotalTokens > 0 {
				count = 1
			}
			return model.ApplyTaskUsageDeltaTx(tx, receipt.UserID, s.realtime.channelID, actual, count)
		}
		if accounting != nil {
			return accounting(tx)
		}
		return nil
	}
	var applied bool
	for attempt := 0; attempt < 3; attempt++ {
		result = moneyport.SettlementResult{}
		refundSelectionRejected := false
		if s.accountAdmission != nil && s.settlementRecovery != nil && delta < 0 {
			// Only the exact built-in wallet may select the callback-free body.
			// A failed selection/settlement never retries through the old callback.
			err = s.validateMeasuredWalletRefund(receipt)
			refundSelectionRejected = err != nil
			if err == nil {
				var refund model.BillingWalletRefundSettlement
				refund, err = model.SettleMeasuredWalletRefund(ctx, receipt, actual, *s.settlementRecovery)
				applied = refund.Applied
				result = measuredWalletRefundResult(refund)
			}
		} else if s.settlementRecovery != nil {
			applied, err = model.SettleRecoverableBillingFinalization(ctx, receipt, actual, *s.settlementRecovery, apply)
		} else {
			applied, err = model.SettleBillingFinalization(ctx, receipt, actual, apply)
		}
		if err == nil {
			break
		}
		// Record each failed attempt independently of its expired/rolled-back
		// transaction. A successful but unacknowledged COMMIT remains settled.
		recordParent := ctx
		if ctx.Err() != nil {
			// At most one final one-second evidence tail after the main budget.
			recordParent = context.Background()
		}
		recordCtx, stop := context.WithTimeout(recordParent, time.Second)
		// The initial intent may have timed out before committing. Preserve the
		// same observed amount/policy in the bounded evidence tail, never infer it
		// later from logs. Existing nonempty/mismatched intents cannot be replaced.
		var recordErr error
		failure := err
		if ctx.Err() != nil {
			failure = errors.Join(err, ctx.Err())
		}
		if refundSelectionRejected {
			// A substituted funding object/order is not executable recovery
			// policy. Preserve measured work as a manual intent; an already
			// committed valid recovery snapshot cannot be overwritten here.
			recordErr = model.RequestBillingSettlement(recordCtx, receipt, actual)
		} else if s.settlementRecovery != nil {
			recordErr = model.RequestRecoverableBillingSettlement(recordCtx, receipt, actual, *s.settlementRecovery)
		}
		if recordErr == nil {
			recordErr = model.RecordBillingSettlementFailure(recordCtx, receipt, actual, failure)
		}
		stop()
		if recordErr != nil {
			code, class := model.BillingSettlementFailureCode(err)
			common.SysError(fmt.Sprintf("event=billing_settlement_evidence_unconfirmed request_id=%q actual_quota=%d source_held=%d code=%s class=%s action=manual_reconciliation", receipt.RequestID, actual, receipt.SourceHeld, code, class))
		}
		if attempt == 2 || ctx.Err() != nil || !model.IsTransientBillingSettlementError(err) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 25 * time.Millisecond):
		}
	}
	if receipt.Source == BillingSourceWallet && (err != nil || !applied || delta == 0) {
		// Cache cleanup has its own bounded budget, including after a lost COMMIT
		// acknowledgement; it cannot classify the financial result as a rollback.
		// Applied nonzero wallet deltas instead clean up in ApplySettlementResult.
		model.RefreshUserQuotaCacheAfterBillingFinalization(receipt.UserID)
	}
	if err != nil {
		// A deadline (like a lost COMMIT ACK) is not proof of rollback. Preserve
		// the frozen receipt for the existing terminal-owner reconciliation.
		s.settlementUncertain = true
		return false, err
	}
	s.settlementUncertain = false
	if s.realtime != nil {
		s.realtime.displayEligible = applied
	}
	if applied && (delta != 0 || receipt.Source == BillingSourceSubscription) {
		funding.ApplySettlementResult(delta, result)
	}
	if applied && receipt.Source == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled, s.fundingSettled = true, true
	s.actualSettled = actual
	return applied, nil
}

func (s *BillingSession) resolveSettlementBeforeReserveLocked() error {
	if s.terminalReceipt == nil {
		return errors.New("missing uncertain settlement receipt")
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stored, err := model.ProbeBillingFinalization(probeCtx, *s.terminalReceipt)
	if err != nil {
		return err
	}
	s.settlementUncertain = false
	if stored == nil {
		s.terminalReceipt = nil
		return nil
	}
	switch stored.State {
	case model.BillingHeld:
		s.terminalReceipt = stored
		return nil
	case model.BillingSettled:
		s.settled = true
		s.fundingSettled = true
		s.actualSettled = stored.ActualQuota
	case model.BillingTaskOwned:
		s.taskOwned = true
	case model.BillingRefunded:
		s.refunded = true
	case model.BillingRefundPending, model.BillingRefundReady, model.BillingRefundReview, model.BillingDeliveryUnknown, model.BillingSettlementReview:
	default:
		return errors.New("unknown billing terminal owner")
	}
	return model.ErrBillingFinalized
}

// refundDurableLocked acquires the durable terminal owner synchronously. The
// worker never has to infer rollback from an error or trust session flags.
func (s *BillingSession) refundDurableLocked() {
	var receipt model.BillingFinalization
	var err error
	if s.reservationUncertain {
		if !s.canRefundUnsentAccountAdmissionReservation() {
			err = model.ErrBillingAccountAdmissionUnavailable
		} else {
			// This is the last acknowledged receipt, not a guessed outcome of
			// the failed reserve. The model reads its current owner under lock.
			receipt = *s.terminalReceipt
		}
	} else {
		receipt, err = s.terminalReceiptLocked()
	}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var owner *model.BillingFinalization
		if s.reservationUncertain {
			owner, err = model.RequestUnsentReservationRefund(ctx, receipt)
		} else {
			owner, err = model.RequestBillingRefund(ctx, receipt)
		}
		cancel()
		if err == nil {
			// Only an acknowledged terminal owner ends reservation uncertainty.
			// Never hydrate funding, held amounts or balances from this intent.
			s.reservationUncertain = false
			s.settlementUncertain = false
			switch owner.State {
			case model.BillingSettled:
				s.settled, s.fundingSettled, s.actualSettled = true, true, owner.ActualQuota
				return
			case model.BillingTaskOwned:
				s.taskOwned = true
				return
			case model.BillingRefunded:
				s.refunded = true
				return
			case model.BillingRefundReady:
				// This flag means ownership is durable, not that SQL has refunded.
				s.refunded = true
				submitImmediateBillingRefund(receipt.RequestID)
				return
			}
		}
	}
	// No money is changed on an unconfirmed admission. A committed v2 intent
	// remains recoverable by its exact owner key, even if this ACK was lost.
	s.settlementUncertain = true
	code, class := model.BillingRefundErrorCode(err)
	common.SysError(fmt.Sprintf("billing refund admission unresolved: request_id=%s code=%s class=%s", receipt.RequestID, code, class))
}

// This authority exists only on the exact selected wallet session whose fresh
// first hold was acknowledged, published to its RelayInfo, and never reached
// the native sender. Initial unknown COMMITs keep their separate fresh-attempt
// barrier; copied/replayed sessions and any attempted send cannot use this path.
func (s *BillingSession) canRefundUnsentAccountAdmissionReservation() bool {
	if s.accountAdmission == nil || s.accountAdmission.initialAcknowledgedOwner != s ||
		s.accountAdmission.dispatchConsumed || !s.reservationUncertain ||
		s.settled || s.refunded || s.taskOwned || s.settlementIntent != nil || s.realtime != nil ||
		s.relayInfo == nil || s.relayInfo.Billing != s || s.terminalReceipt == nil ||
		s.validateBillingAccountAdmissionSelection() != nil {
		return false
	}
	r, original := s.terminalReceipt, s.accountAdmission.authorization
	return r.State == model.BillingHeld && r.RequestID == original.RequestID && r.UserID == original.UserID &&
		r.Source == original.Source && r.TokenID == original.TokenID && r.TokenFingerprint == original.TokenFingerprint &&
		r.PreConsumed > 0 && r.PreConsumed == s.preConsumedQuota && r.TokenHeld == s.tokenConsumed &&
		r.ActualQuota == 0 && r.SettlementRecovery == "" && r.TaskID == 0 && r.TaskPublicID == ""
}
