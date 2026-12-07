package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/pkg/walletport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type transactionalReservationFunding interface {
	PreConsumeInTx(*gorm.DB, int) (moneyport.SettlementResult, error)
	ReserveInTx(*gorm.DB, int) (moneyport.SettlementResult, error)
	ApplyReservationResult(int, moneyport.SettlementResult)
}

// billingAccountAdmissionSelection binds one already-qualified request to its
// original billing owner and exactly one composed wallet object. With runtime
// configuration off, nil selection retains the existing billing path.
type billingAccountAdmissionSelection struct {
	policy                   model.BillingAccountAdmissionPolicy
	authorization            model.BillingFinalization
	tokenUnlimited           bool
	billingModel             string
	quote                    int
	fundingProof             *moneyport.WalletAdmissionProof
	ingress                  *billingAdmissionIngressPin
	initialAcknowledgedOwner *BillingSession                       // Only the exact fresh session receives its initial COMMIT witness.
	dispatchConsumed         bool                                  // Protected by the owning BillingSession mutex.
	dispatchTrace            *billingAccountAdmissionDispatchTrace // Diagnostics only; never consulted by admission.
	upstreamOrigin           string
}

// NewBillingSession selects this after the authenticated runtime ingress and
// bounded output quote. The constructor retains the original wallet/Key owner;
// no error permits fallback to a subscription or an unguarded constructor.
func newBillingSessionWithAccountAdmission(c *gin.Context, info *relaycommon.RelayInfo, quota int, policy model.BillingAccountAdmissionPolicy) (*BillingSession, *types.NewAPIError) {
	selection, err := bindBillingAccountAdmissionSelection(c, info, quota, policy)
	if err != nil {
		return nil, billingAccountAdmissionReservationError(c, err)
	}
	walletPolicy, err := walletport.Default()
	if err != nil {
		return nil, billingAccountAdmissionReservationError(c, model.ErrBillingAccountAdmissionUnavailable)
	}
	// Read the approved wallet order once from the composed wallet policy using
	// the pinned effective billing model, never from mutable RelayInfo later.
	request, err := selection.walletFactoryRequest(walletPolicy.AccountOrder(selection.billingModel))
	if err != nil {
		return nil, billingAccountAdmissionReservationError(c, err)
	}
	funding, proof, err := createAccountAdmissionWallet(request)
	if err != nil {
		return nil, billingAccountAdmissionReservationError(c, model.ErrBillingAccountAdmissionUnavailable)
	}
	selection.fundingProof = proof
	pin := selection.authorization
	session := &BillingSession{
		lang: i18n.StatedLang(c), relayInfo: info, funding: funding,
		billingIdentity: &pin, accountAdmission: selection,
	}
	// Always attempt the positive hold. The locked canonical wallet/Key write
	// is authoritative for funds; no trust-zero or advisory cached balance gate.
	if err := session.reserveDurableLocked(selection.quote, true); err != nil {
		return nil, billingReservationRetryError(c, err)
	}
	return session, nil
}

func bindBillingAccountAdmissionSelection(c *gin.Context, info *relaycommon.RelayInfo, quota int, policy model.BillingAccountAdmissionPolicy) (*billingAccountAdmissionSelection, error) {
	if c == nil || c.Request == nil || c.Request.Method != http.MethodPost || c.Request.Context().Err() != nil ||
		info == nil || info.Billing != nil || info.IsPlayground || info.TaskRelayInfo != nil ||
		info.RelayFormat == types.RelayFormatOpenAIRealtime || info.PriceData.FreeModel || info.QuotaClamp != nil ||
		info.UserId <= 0 || info.TokenId <= 0 || info.TokenKey == "" || info.RequestId == "" ||
		common.NormalizeBillingPreference(info.UserSetting.BillingPreference) != "wallet_only" ||
		quota <= 0 || quota > common.MaxQuota ||
		!policy.Enabled || policy.UserID != info.UserId || policy.MaxPending <= 0 ||
		policy.MaxReservedQuota <= 0 || policy.MaxReservedQuota > int64(common.MaxQuota) || policy.Revision <= 0 {
		return nil, model.ErrBillingAccountAdmissionUnavailable
	}
	// These are server-owned authenticated context fields, not user headers.
	requestID, ok := c.Request.Context().Value(common.RequestIdKey).(string)
	unlimited, unlimitedKnown := common.GetContextKeyType[bool](c, constant.ContextKeyTokenUnlimited)
	settings, settingsKnown := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
	billingModel := info.GetBillingModelName()
	if !ok || !unlimitedKnown || !settingsKnown || billingModel == "" ||
		common.NormalizeBillingPreference(settings.BillingPreference) != "wallet_only" ||
		requestID != info.RequestId || c.GetString(common.RequestIdKey) != info.RequestId ||
		common.GetContextKeyInt(c, constant.ContextKeyUserId) != info.UserId ||
		common.GetContextKeyInt(c, constant.ContextKeyTokenId) != info.TokenId ||
		common.GetContextKeyString(c, constant.ContextKeyTokenKey) != info.TokenKey ||
		unlimited != info.TokenUnlimited {
		return nil, model.ErrBillingAccountAdmissionUnavailable
	}
	return &billingAccountAdmissionSelection{
		policy: policy, tokenUnlimited: info.TokenUnlimited, billingModel: billingModel, quote: quota,
		authorization: model.BillingFinalization{RequestID: info.RequestId, UserID: info.UserId,
			Source: BillingSourceWallet, TokenID: info.TokenId, TokenFingerprint: model.BillingTokenFingerprint(info.TokenKey)},
	}, nil
}

func (s *billingAccountAdmissionSelection) walletFactoryRequest(order []string) (moneyport.FactoryRequest, error) {
	// Accept only the reviewed wallet policy orders. Never broaden a failed,
	// malformed or missing composition policy into a different debit order.
	bonus := len(order) == 3 && order[0] == walletport.AccountBonus
	if !(len(order) == 2 || bonus) ||
		order[len(order)-2] != walletport.AccountReward || order[len(order)-1] != walletport.AccountPaid {
		return moneyport.FactoryRequest{}, model.ErrBillingAccountAdmissionUnavailable
	}
	return moneyport.FactoryRequest{
		UserID: s.authorization.UserID, RequestID: s.authorization.RequestID,
		BillingModel: s.billingModel, Amount: s.quote, AccountOrder: append([]string(nil), order...),
	}, nil
}

// This verifies local ownership/composition only. The model transaction still
// re-reads the policy revision, catalog qualification and total exposure.
func (s *BillingSession) validateBillingAccountAdmissionSelection() error {
	if s.accountAdmission == nil {
		return nil
	}
	if !hasAccountAdmissionWalletProof(s.accountAdmission.fundingProof, s.funding) ||
		s.relayInfo == nil || s.billingIdentity == nil ||
		s.funding.Source() != BillingSourceWallet || !s.durableTerminalSource() ||
		s.trusted || s.taskOwned || s.realtime != nil {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	if _, ok := s.funding.(transactionalReservationFunding); !ok {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	if _, ok := s.funding.(transactionalSettlementFunding); !ok {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	if _, ok := s.funding.(moneyport.FundingReceipt); !ok {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	pinned := s.accountAdmission.authorization
	info := s.relayInfo
	if !s.hasOriginalAccountAdmissionIdentity() || info.RequestId != pinned.RequestID || info.UserId != pinned.UserID || info.IsPlayground ||
		info.TokenId != pinned.TokenID || model.BillingTokenFingerprint(info.TokenKey) != pinned.TokenFingerprint ||
		info.TokenUnlimited != s.accountAdmission.tokenUnlimited || info.GetBillingModelName() != s.accountAdmission.billingModel {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	return nil
}

func (s *BillingSession) hasOriginalAccountAdmissionIdentity() bool {
	pinned, current := s.accountAdmission.authorization, s.billingIdentity
	return current != nil && current.RequestID == pinned.RequestID && current.UserID == pinned.UserID &&
		current.Source == pinned.Source && current.TokenID == pinned.TokenID && current.TokenFingerprint == pinned.TokenFingerprint
}

func (s *BillingSession) reserveBillingFinalization(ctx context.Context, previous *model.BillingFinalization, target int, apply func(*gorm.DB, *model.BillingFinalization) error, inspect ...func(*gorm.DB, model.BillingFinalization) error) (model.BillingFinalization, model.BillingReservationAttempt, error) {
	if s.accountAdmission != nil {
		return model.ReserveBillingFinalizationWithAccountAdmission(ctx, *s.billingIdentity, previous, target,
			s.accountAdmission.policy, apply)
	}
	// Default-off callers retain the exact API. With runtime configured the
	// model rechecks enrollment before any ordinary durable funding callback.
	return model.ReserveBillingFinalization(ctx, *s.billingIdentity, previous, target, apply, inspect...)
}

// The canonical wallet's TotalAfter is the same locked three-wallet aggregate
// immediately after the fresh debit. Capture the original pre-hold quota for
// the existing low-balance reminder without a separate advisory balance read.
func accountAdmissionInitialQuotaBefore(result moneyport.SettlementResult, target int) (int, error) {
	if !result.ReceiptKnown || result.Replayed || target <= 0 || target > common.MaxQuota ||
		result.SourceHeld != target || result.TotalAfter < 0 || result.TotalAfter > common.MaxWalletQuota-target {
		return 0, model.ErrBillingAccountAdmissionUnavailable
	}
	return result.TotalAfter + target, nil
}

func requireFreshAccountAdmissionInitialReceipt(attempt model.BillingReservationAttempt) error {
	if !attempt.Applied || !attempt.FreshInitialPrepared {
		// An existing or ambiguous hold is not permission to dispatch or refund.
		return model.ErrBillingAccountAdmissionUnavailable
	}
	return nil
}

func (s *BillingSession) reserveDurableLocked(target int, initial bool, initialIngress ...*gin.Context) error {
	if err := s.validateBillingAccountAdmissionSelection(); err != nil {
		return err
	}
	if s.accountAdmission != nil && initial && target != s.accountAdmission.quote {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	funding, ok := s.funding.(transactionalReservationFunding)
	if !ok {
		return errors.New("durable funding source cannot reserve atomically")
	}
	s.captureBillingIdentity()
	if s.billingIdentity == nil {
		return errors.New("missing billing reservation identity")
	}
	var previous *model.BillingFinalization
	if !initial {
		r, err := s.terminalReceiptLocked()
		if err != nil {
			return err
		}
		previous = &r
	}
	var result moneyport.SettlementResult
	var selectedQuotaBefore int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var stored model.BillingFinalization
	var attempt model.BillingReservationAttempt
	var err error
	if s.accountAdmission != nil && initial {
		stored, attempt, selectedQuotaBefore, err = s.reserveInitialWalletWithAccountAdmission(ctx, target)
	} else {
		stored, attempt, err = s.reserveBillingFinalization(ctx, previous, target, func(tx *gorm.DB, receipt *model.BillingFinalization) error {
			var sourceErr error
			if initial {
				result, sourceErr = funding.PreConsumeInTx(tx, target)
			} else {
				result, sourceErr = funding.ReserveInTx(tx, target)
			}
			if sourceErr != nil {
				return sourceErr
			}
			if result.Replayed {
				return errors.New("source reservation exists without its atomic held receipt")
			}
			receipt.SourceHeld = result.SourceHeld
			receipt.Paid, receipt.Bonus, receipt.Reward = 0, 0, 0
			if receipt.Source == BillingSourceWallet {
				if !result.ReceiptKnown {
					return errors.New("wallet reservation has no authoritative receipt")
				}
				for _, share := range result.OutstandingShares {
					switch model.LedgerAccount(share.Account) {
					case model.AccountPaid:
						receipt.Paid += share.Amount
					case model.AccountBonus:
						receipt.Bonus += share.Amount
					case model.AccountReward:
						receipt.Reward += share.Amount
					default:
						return errors.New("unknown wallet reservation account")
					}
				}
			} else {
				receipt.SubscriptionID, receipt.SubscriptionPeriod = result.SourceID, result.SourcePeriod
			}
			tokenDelta := target
			if previous != nil {
				tokenDelta -= previous.PreConsumed
			}
			unlimited := s.relayInfo.TokenUnlimited
			if s.accountAdmission != nil {
				unlimited = s.accountAdmission.tokenUnlimited
			}
			if err := model.ReserveBillingTokenTx(tx, receipt, tokenDelta, unlimited); err != nil {
				return err
			}
			if receipt.TokenID > 0 {
				receipt.TokenHeld += tokenDelta
			}
			return nil
		}, func(tx *gorm.DB, r model.BillingFinalization) error {
			var readErr error
			result, readErr = s.reservationResultTx(tx, r)
			return readErr
		})
	}
	cancel()
	cacheUserID := s.relayInfo.UserId
	if s.accountAdmission != nil {
		cacheUserID = s.accountAdmission.authorization.UserID
	}
	model.RefreshUserQuotaCacheAfterBillingFinalization(cacheUserID)
	if err != nil {
		s.reservationUncertain = true
		if initial && attempt.FreshInitialPrepared {
			// No caller has received this new session, hence this attempt cannot
			// have dispatched upstream. Do not use this authority for a replayed
			// held owner or a later reserve on an already live session.
			s.refundFailedInitialReservation(stored)
		}
		return err // Preserve the original failure; never dispatch after recovery.
	}
	if s.accountAdmission != nil {
		if initial {
			if err := requireFreshAccountAdmissionInitialReceipt(attempt); err != nil {
				return err
			}
			// Never publish a rejected, replayed or uncertain hold's balance.
			s.relayInfo.UserQuota = selectedQuotaBefore
		}
		// Selected wallet readback is a pure projection of the committed row.
		// Do not hand a mutable transaction to inspect after its cap check.
		result = billingReservationResultFromReceipt(stored)
	}
	funding.ApplyReservationResult(stored.PreConsumed, result)
	s.applyHeldReceipt(stored)
	if s.accountAdmission != nil && initial {
		s.accountAdmission.initialAcknowledgedOwner = s
	}
	if s.accountAdmission == nil && initial && len(initialIngress) == 1 {
		s.noteScopedChatInitialHold(initialIngress[0], target, attempt)
	}
	return nil
}

func billingReservationResultFromReceipt(r model.BillingFinalization) moneyport.SettlementResult {
	result := moneyport.SettlementResult{ReceiptKnown: true, SourceHeld: r.SourceHeld, SourceID: r.SubscriptionID, SourcePeriod: r.SubscriptionPeriod}
	for _, share := range r.Shares() {
		result.OutstandingShares = append(result.OutstandingShares, moneyport.AccountShare{Account: string(share.Account), Amount: share.Amount})
	}
	return result
}

func (s *BillingSession) reservationResultTx(tx *gorm.DB, r model.BillingFinalization) (moneyport.SettlementResult, error) {
	result := billingReservationResultFromReceipt(r)
	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		identity, err := model.GetSubscriptionBillingIdentityTx(tx, r.RequestID, r.UserID, r.SubscriptionID, r.SubscriptionPeriod, int64(r.SourceHeld))
		if err != nil {
			return result, err
		}
		if identity.PreConsumed != sub.amount {
			return result, errors.New("subscription reservation replay original amount mismatch")
		}
		result.OriginalAmount = int(identity.PreConsumed)
		// A new period is not an old-request preconsume snapshot. Preserve the
		// frozen monetary authorization but explicitly suppress advisory balance
		// math/notifications when its period has already rolled over.
		var allowance model.UserSubscription
		if err := tx.Where("id = ? AND user_id = ?", r.SubscriptionID, r.UserID).First(&allowance).Error; err != nil {
			return result, err
		}
		result.SnapshotUnknown = allowance.QuotaPeriod != r.SubscriptionPeriod
		if !result.SnapshotUnknown {
			result.AmountTotal, result.AmountUsedAfter = allowance.AmountTotal, allowance.AmountUsed
		}
		result.SourcePlanID = allowance.PlanId
		var plan model.SubscriptionPlan
		if err := tx.Select("id", "title").First(&plan, allowance.PlanId).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return result, err
		}
		result.SourcePlanTitle = plan.Title
	}
	return result, nil
}

func (s *BillingSession) applyHeldReceipt(r model.BillingFinalization) {
	s.terminalReceipt = &r
	s.preConsumedQuota = r.PreConsumed
	s.tokenConsumed = r.TokenHeld
	if s.relayInfo.IsPlayground {
		s.tokenConsumed = r.PreConsumed
	}
	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		s.extraReserved = sub.reserveDelta
	}
	s.reservationUncertain = false
	s.syncRelayInfo()
}

func (s *BillingSession) resolveReservationLocked() error {
	if s.accountAdmission != nil && (!s.hasOriginalAccountAdmissionIdentity() ||
		!hasAccountAdmissionWalletProof(s.accountAdmission.fundingProof, s.funding)) {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	// This is original-owner recovery only. It does not select another wallet
	// or require an enabled policy to reconcile an already-dispatched request.
	if s.billingIdentity == nil {
		return errors.New("missing uncertain reservation authorization")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result moneyport.SettlementResult
	r, err := model.ReadBillingReservation(ctx, *s.billingIdentity, func(tx *gorm.DB, r model.BillingFinalization) error {
		var readErr error
		result, readErr = s.reservationResultTx(tx, r)
		return readErr
	})
	if err != nil {
		return err
	}
	if r.State != model.BillingHeld {
		return model.ErrBillingFinalized
	}
	funding, ok := s.funding.(transactionalReservationFunding)
	if !ok {
		return errors.New("unsupported reservation recovery")
	}
	funding.ApplyReservationResult(r.PreConsumed, result)
	s.applyHeldReceipt(*r)
	return nil
}

// refundFailedInitialReservation crosses the unique-owner barrier directly.
// A separate SELECT could miss an in-flight INSERT; RequestBillingRefund instead
// waits for its outcome, checks the exact receipt/source and atomically admits
// the existing queue. No balance, replacement token or source-only row is used
// to infer a refund. This also closes zero-held trusted reservations.
func (s *BillingSession) refundFailedInitialReservation(receipt model.BillingFinalization) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	owner, err := model.RequestBillingRefund(ctx, receipt)
	cancel()
	if err == nil {
		if owner.State == model.BillingRefundReady {
			submitImmediateBillingRefund(receipt.RequestID)
		}
		return
	}
	code, _ := model.BillingRefundErrorCode(err)
	// owner_missing proves the initial transaction rolled back, through the
	// unique-key barrier's private claim which was itself rolled back.
	if code == "owner_missing" {
		return
	}
	logInitialReservationRefundFailure(receipt.RequestID, "refund_admission", err)
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if recordErr := model.RecordInitialReservationRefundFailure(ctx, receipt); recordErr != nil {
		logInitialReservationRefundFailure(receipt.RequestID, "review_metadata", recordErr)
	}
}

func logInitialReservationRefundFailure(requestID, stage string, failure error) {
	// Preserve the frozen server-generated identity or explicitly report its
	// absence; never export arbitrary internal text, credentials or raw errors.
	if len(requestID) > 64 {
		requestID = ""
	}
	for _, char := range requestID {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_') {
			requestID = ""
			break
		}
	}
	code, class := model.BillingRefundErrorCode(failure)
	logger.LogError(context.Background(), fmt.Sprintf("event=billing_initial_reservation_refund_unresolved priority=high request_id=%q request_id_unavailable=%t stage=%s code=%s class=%s action=manual_reconciliation", requestID, requestID == "", stage, code, class))
}
