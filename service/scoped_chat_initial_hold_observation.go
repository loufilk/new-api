package service

import (
	"crypto/subtle"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// An observation is a category of the initial transaction's local result. It
// is not a lease, durable dispatch claim, new financial owner, or retry permit.
type scopedChatInitialHoldAck uint8

const (
	scopedChatInitialHoldUnavailable scopedChatInitialHoldAck = iota
	scopedChatInitialHoldExistingAck
	scopedChatInitialHoldFreshAck
)

type scopedChatInitialHoldObservation struct {
	ack     scopedChatInitialHoldAck
	lineage *textOutputReservationIngressLineage
	// applyHeldReceipt publishes a detached immutable row; later funds changes
	// or recovery replace it with another pointer rather than rewriting this.
	receipt            *model.BillingFinalization
	reservationAttempt model.BillingReservationAttempt
}

// TokenUnlimited here is only the authenticated RelayInfo snapshot. A paired
// result does not prove a current Key generation, revision or finite status.
func scopedChatInitialHoldCandidate(info *relaycommon.RelayInfo, target int) bool {
	return info != nil && info.RelayFormat == types.RelayFormatOpenAI && info.RelayMode == relayconstant.RelayModeChatCompletions &&
		!info.IsPlayground && !info.IsChannelTest && !info.TokenUnlimited && info.RetryIndex == 0 && info.ForcePreConsume &&
		!info.PriceData.FreeModel && info.OutputReservation != nil && info.OutputReservation.Mode == "enforce" &&
		target > 0 && target <= common.MaxQuota
}

// Check the ordinary ingress identity without calling the diagnostic worker's
// revalidation hook. Two separate Gin engines can register the same Chat path;
// even malformed internal diagnostic markers reserve that path for its owner.
func scopedChatInitialHoldLineage(c *gin.Context, info *relaycommon.RelayInfo) *textOutputReservationIngressLineage {
	lineage, err := scopedChatBodyLineage(c, info.UserId, info.TokenId)
	if err != nil {
		return nil
	}
	if _, present := common.GetContextKey(c, constant.ContextKeyKeyDiagnosticTokenID); present {
		return nil
	}
	if _, present := common.GetContextKey(c, constant.ContextKeyKeyDiagnosticAuthority); present {
		return nil
	}
	// Ordinary RequestId middleware generates these independent of HTTP input.
	// This observer has no fallback for missing or changed server facts.
	ginID := c.GetString(common.RequestIdKey)
	contextID, _ := c.Request.Context().Value(common.RequestIdKey).(string)
	if ginID == "" || ginID != contextID || ginID != info.RequestId {
		return nil
	}
	return lineage
}

// noteScopedChatInitialHold is only invoked after the initial writer returned
// nil and published its held row. The initial BillingSession is still owned by
// its constructor at this point (not yet reachable through RelayInfo.Billing).
// No other path, especially an ACK error or later row readback, calls it.
func (s *BillingSession) noteScopedChatInitialHold(c *gin.Context, target int, attempt model.BillingReservationAttempt) {
	if s.scopedChatInitialHold.ack != scopedChatInitialHoldUnavailable || !scopedChatInitialHoldCandidate(s.relayInfo, target) ||
		!s.matchesScopedChatInitialHeldReceipt(target) {
		return
	}
	lineage := scopedChatInitialHoldLineage(c, s.relayInfo)
	if lineage == nil {
		return
	}
	// The writer can return the already held owner with a nil error, without
	// applying the initial reservation. FreshInitialPrepared alone can also
	// survive a failed acknowledgement; it is never enough. These categories
	// reflect only the returned writer result, not independent commit evidence.
	var ack scopedChatInitialHoldAck
	switch {
	case attempt.Applied && attempt.FreshInitialPrepared:
		ack = scopedChatInitialHoldFreshAck
	case !attempt.Applied && !attempt.FreshInitialPrepared:
		ack = scopedChatInitialHoldExistingAck
	default:
		return
	}
	s.scopedChatInitialHold = scopedChatInitialHoldObservation{ack: ack, lineage: lineage, receipt: s.terminalReceipt, reservationAttempt: attempt}
}

// readScopedChatInitialHoldAck uses only the existing session and paired pin.
// It remains intentionally uncalled. A fresh category never authorizes .Do,
// another hold, a refund, or fallback. It can be read more than once and is not
// a cross-process or append-only witness. Body/tariff/sender/attempt/credential
// generation proof and one-time dispatch authority are separate prerequisites.
func readScopedChatInitialHoldAck(c *gin.Context, info *relaycommon.RelayInfo, target int) scopedChatInitialHoldAck {
	if info == nil {
		return scopedChatInitialHoldUnavailable
	}
	s, ok := info.Billing.(*BillingSession)
	if !ok || s == nil {
		return scopedChatInitialHoldUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.relayInfo != info || !scopedChatInitialHoldCandidate(info, target) {
		return scopedChatInitialHoldUnavailable
	}
	lineage := scopedChatInitialHoldLineage(c, info)
	observation := s.scopedChatInitialHold
	if lineage == nil || observation.lineage != lineage || observation.receipt != s.terminalReceipt ||
		!s.matchesScopedChatInitialHeldReceipt(target) {
		return scopedChatInitialHoldUnavailable
	}
	switch observation.ack {
	case scopedChatInitialHoldExistingAck, scopedChatInitialHoldFreshAck:
		return observation.ack
	default:
		return scopedChatInitialHoldUnavailable
	}
}

// Called only by the unpublished constructor or with mu held. Never invokes
// FundingSource, terminalReceiptLocked, lazy identity capture or a DB probe.
func (s *BillingSession) matchesScopedChatInitialHeldReceipt(target int) bool {
	info, held, auth := s.relayInfo, s.terminalReceipt, s.billingIdentity
	if info == nil || held == nil || auth == nil || s.trusted || s.realtime != nil || s.reservationUncertain ||
		s.settlementUncertain || s.settlementIntent != nil || s.settlementRecovery != nil ||
		s.settled || s.fundingSettled || s.refunded || s.taskOwned ||
		held.State != model.BillingHeld || held.PreConsumed != target || held.SourceHeld != target || held.TokenHeld != target ||
		s.preConsumedQuota != target || s.tokenConsumed != target || info.FinalPreConsumedQuota != target ||
		held.RequestID == "" || held.RequestID != auth.RequestID || held.RequestID != info.RequestId ||
		held.UserID <= 0 || held.UserID != auth.UserID || held.UserID != info.UserId ||
		held.TokenID <= 0 || held.TokenID != auth.TokenID || held.TokenID != info.TokenId || info.TokenKey == "" ||
		held.Source != auth.Source || held.Source != info.BillingSource ||
		(held.Source != BillingSourceWallet && held.Source != BillingSourceSubscription) {
		return false
	}
	return len(held.TokenFingerprint) == 64 &&
		subtle.ConstantTimeCompare([]byte(held.TokenFingerprint), []byte(auth.TokenFingerprint)) == 1 &&
		subtle.ConstantTimeCompare([]byte(held.TokenFingerprint), []byte(model.BillingTokenFingerprint(info.TokenKey))) == 1
}
