package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FundedLaneV1DispatchAttempt struct{ state *fundedLaneV1DispatchState }
type fundedLaneV1DispatchState struct {
	used        atomic.Bool
	runtime     *FundedLaneRuntimeV1
	owner       PaidLaneV1OwnerRef
	outbound    [sha256.Size]byte
	clientIP    string
	originalCtx context.Context
}

func (r *FundedLaneRuntimeV1) PrepareFencedDispatch(ctx context.Context, ref PaidLaneV1OwnerRef, outbound [sha256.Size]byte, clientIP string) (PaidLaneV1Receipt, *FundedLaneV1DispatchAttempt, error) {
	if !r.valid() {
		return PaidLaneV1Receipt{}, nil, ErrFundedLaneV1Unavailable
	}
	receipt, fresh, err := r.store.MarkDispatch(ctx, ref, outbound, clientIP)
	if err != nil {
		return PaidLaneV1Receipt{}, nil, err
	}
	if !fresh || !receipt.Committed || receipt.Replayed || receipt.State != "lane_dispatched_v1" || ctx.Err() != nil {
		return PaidLaneV1Receipt{}, nil, errBillingLaneV1Owner
	}
	return receipt, &FundedLaneV1DispatchAttempt{state: &fundedLaneV1DispatchState{runtime: r, owner: ref, outbound: outbound, clientIP: clientIP, originalCtx: ctx}}, nil
}

// Send fences one HTTP attempt through receipt of response headers. The trusted
// callback must prohibit redirect/retry and return at headers; it owns the body
// and reads the native terminal response afterwards. The transport context
// remains bound to the original request after this database transaction ends,
// so a 120-second SSE does not retain a connection, root wallet or Key lock.
// Unknown commit/delivery consumes the attempt and preserves its original hold.
func (a *FundedLaneV1DispatchAttempt) Send(ctx context.Context, body []byte, headersOnly func(context.Context, []byte) error) error {
	if a == nil || a.state == nil || !a.state.used.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil || headersOnly == nil {
		return errBillingLaneV1Owner
	}
	s := a.state
	frozen := bytes.Clone(body)
	if s.originalCtx == nil || s.originalCtx.Err() != nil || sha256.Sum256(frozen) != s.outbound || !s.runtime.valid() {
		return errBillingLaneV1Owner
	}
	callCtx, cancel := context.WithTimeout(s.originalCtx, 30*time.Second)
	defer cancel()
	stopCaller := context.AfterFunc(ctx, cancel)
	defer stopCaller()
	transportCtx, stopTransport := context.WithCancel(s.originalCtx)
	stopDB := context.AfterFunc(callCtx, stopTransport)
	success := false
	defer func() {
		stopDB()
		if !success {
			stopTransport()
		}
	}()
	err := s.runtime.transaction(callCtx, func(tx *gorm.DB) error {
		fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
		if err := s.lockAuthorizationTx(tx); err != nil {
			return err
		}
		if err := headersOnly(transportCtx, frozen); err != nil {
			return err
		}
		if callCtx.Err() != nil || transportCtx.Err() != nil {
			return errBillingLaneV1Owner
		}
		var alive int
		return fresh().Raw("SELECT 1").Scan(&alive).Error
	})
	if err != nil {
		return err
	}
	// Detach the header transaction's timeout before canceling that context.
	// The original request cancellation still reaches the response body.
	if !stopDB() && callCtx.Err() != nil {
		return errBillingLaneV1Owner
	}
	if transportCtx.Err() != nil || ctx.Err() != nil {
		return errBillingLaneV1Owner
	}
	success = true
	return nil
}

// Both send boundaries retain the same original authorization and control locks.
// The caller chooses only when its trusted transport has completed the fence.
func (s *fundedLaneV1DispatchState) lockAuthorizationTx(tx *gorm.DB) error {
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	authority, err := lockBillingLaneV1GroupAuthorityForCapabilityTx(tx, s.runtime.store.cap)
	if err != nil {
		return err
	}
	b := s.owner.binding()
	var control billingLaneV1Control
	if err := fresh().Raw("SELECT * FROM public.lock_lane_dispatch_control_v1(?,?,?)", b.LaneID, b.Epoch, b.Generation).Scan(&control).Error; err != nil {
		return err
	}
	if control.LaneID != b.LaneID || control.LastEpoch != b.Epoch || control.LastGeneration != b.Generation || control.UserID != b.UserID || control.TokenID != b.TokenID || control.TokenFingerprint != b.TokenFingerprint {
		return errBillingLaneV1Owner
	}
	var owner billingLaneV1Owner
	if err := fresh().Clauses(clause.Locking{Strength: "SHARE"}).Table("public.billing_finalizations").Where("request_id=?", s.owner.RequestID).Take(&owner).Error; err != nil {
		return err
	}
	receipt, err := paidLaneV1ReceiptFromOwner(s.owner, owner, true)
	if err != nil || owner.State != "lane_dispatched_v1" || owner.ActualQuota != 0 {
		return errBillingLaneV1Owner
	}
	quote, err := paidlanequote.Decode(receipt.Quote)
	if err != nil || quote.Version != 2 || quote.OutboundDigest != s.outbound {
		return errBillingLaneV1Owner
	}
	var grant billingLaneV1Grant
	if err := fresh().Clauses(clause.Locking{Strength: "KEY SHARE"}).Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Take(&grant).Error; err != nil {
		return err
	}
	if !grant.valid() || !grant.Binding.same(b) || grant.Held < owner.SourceHeld || grant.OpenRequests < 1 {
		return errBillingLaneV1Owner
	}
	// Installed security mutation triggers first lock every affected lane's
	// control, then stop grants. MVCC reads here therefore need no root lock.
	var user User
	var token Token
	if err := fresh().First(&user, b.UserID).Error; err != nil {
		return err
	}
	if err := fresh().Where("unlimited_quota IS FALSE").First(&token, b.TokenID).Error; err != nil {
		return err
	}
	var now int64
	if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
		return err
	}
	if err := billingLaneV1CheckKeyAuthority(user, token, grant, owner, authority, billingLaneV1KeyRequest{Source: billingLaneV1Source, ClientIP: s.clientIP, KeyFingerprint: b.TokenFingerprint, Model: quote.Model, Group: quote.Group}, now); err != nil {
		return err
	}
	return nil
}
