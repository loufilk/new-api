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

// A dispatch attempt can only be obtained from this store's fresh acknowledged
// mark. Copies share one consumption bit; a recovered owner or a new process
// cannot construct another attempt from a receipt. The store remains sealed.
type PaidLaneV1DispatchAttempt struct {
	state *paidLaneV1DispatchAttemptState
}

type paidLaneV1DispatchAttemptState struct {
	used        atomic.Bool
	store       *PaidLaneV1Store
	owner       PaidLaneV1OwnerRef
	outbound    [sha256.Size]byte
	clientIP    string
	originalCtx context.Context
}

func (s *PaidLaneV1Store) PrepareFencedDispatch(ctx context.Context, ref PaidLaneV1OwnerRef, outbound [sha256.Size]byte, clientIP string) (PaidLaneV1Receipt, *PaidLaneV1DispatchAttempt, error) {
	receipt, fresh, err := s.MarkDispatch(ctx, ref, outbound, clientIP)
	if err != nil {
		return PaidLaneV1Receipt{}, nil, err
	}
	if !fresh || !receipt.Committed || receipt.Replayed || receipt.State != "lane_dispatched_v1" || ctx.Err() != nil {
		return PaidLaneV1Receipt{}, nil, errBillingLaneV1Owner
	}
	return receipt, &PaidLaneV1DispatchAttempt{state: &paidLaneV1DispatchAttemptState{
		store: s, owner: ref, outbound: outbound, clientIP: clientIP, originalCtx: ctx,
	}}, nil
}

// Send holds the original control's SHARE lock across the one callback,
// including its complete buffered response read. Stop locks that control for
// update: it wins before the callback, or waits for this transaction. The grant
// takes KEY SHARE, so other same-generation reservations/settlements can commit.
// Original scope rows are locked in namespace -> user -> Key -> control ->
// owner -> grant order. No caller transaction or cached authority is accepted.
//
// The trusted callback must consume these bytes once, honor ctx, and prohibit
// redirect/retry. It is invoked at most once, even on a failed/unknown COMMIT.
// A DB disconnect cannot retract a request already on the network. This sealed
// local contract still needs controlled egress and old-writer exclusion before
// live cutover; a lease or a successful SQL check alone is not such exclusion.
func (a *PaidLaneV1DispatchAttempt) Send(ctx context.Context, body []byte, send func(context.Context, []byte) error) error {
	if a == nil || a.state == nil || !a.state.used.CompareAndSwap(false, true) ||
		ctx == nil || ctx.Err() != nil || send == nil {
		return errBillingLaneV1Owner
	}
	s := a.state
	frozen := bytes.Clone(body)
	if s.originalCtx == nil || s.originalCtx.Err() != nil || sha256.Sum256(frozen) != s.outbound {
		return errBillingLaneV1Owner
	}
	if err := s.store.validate(ctx, s.owner); err != nil {
		return err
	}
	// Neither a fresh Background nor a copied attempt can replace the request's
	// original cancellation lifecycle. The bounded fixture does not hold a DB
	// transaction through an unbounded stream.
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stopOriginal := context.AfterFunc(s.originalCtx, cancel)
	defer stopOriginal()
	err := s.store.db.Session(&gorm.Session{NewDB: true, Context: callCtx}).Transaction(func(tx *gorm.DB) error {
		_, remaining, err := s.lockDispatchAuthorityTx(tx)
		if err != nil {
			return err
		}
		fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
		transportCtx, stopTransport := context.WithTimeout(callCtx, remaining)
		defer stopTransport()
		if transportCtx.Err() != nil || s.originalCtx.Err() != nil {
			return errBillingLaneV1Owner
		}
		if err := send(transportCtx, frozen); err != nil {
			return err
		}
		if transportCtx.Err() != nil || s.originalCtx.Err() != nil {
			return errBillingLaneV1Owner
		}
		// A connection lost while HTTP was in flight cannot yield a successful
		// fence result or downstream usage acknowledgement, even if HTTP read
		// completed. Keep the original dispatched hold for reconciliation.
		var alive int
		return fresh().Raw("SELECT 1").Scan(&alive).Error
	})
	if err != nil {
		return err
	}
	if callCtx.Err() != nil || s.originalCtx.Err() != nil {
		return errBillingLaneV1Owner
	}
	return nil
}

// Both sealed transports take the same fresh authority and original-owner locks.
// The caller retains this transaction until its own native dispatch boundary;
// this helper never creates a permit that survives the transaction.
func (s *paidLaneV1DispatchAttemptState) lockDispatchAuthorityTx(tx *gorm.DB) (paidlanequote.Quote, time.Duration, error) {
	if err := requireBillingLaneV1OwnerFixtureTx(tx, s.store.cap); err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	// Scope and control SHARE locks block revocation. The grant below uses
	// compatible KEY SHARE so its ordinary money updates need not wait for
	// upstream I/O. GuardDB verifies this PostgreSQL transaction.
	shared := func() *gorm.DB { return fresh().Clauses(clause.Locking{Strength: "SHARE"}) }
	authority, err := lockBillingLaneV1GroupAuthorityTx(tx)
	if err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	b := s.owner.binding()
	var user User
	var token Token
	if err := shared().First(&user, b.UserID).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	if err := shared().Where("unlimited_quota IS FALSE").First(&token, b.TokenID).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	var control billingLaneV1Control
	if err := fresh().Raw("SELECT * FROM public.lock_lane_dispatch_control_v1(?,?,?)", b.LaneID, b.Epoch, b.Generation).Scan(&control).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	if control.LaneID != b.LaneID || control.LastEpoch != b.Epoch || control.LastGeneration != b.Generation ||
		control.UserID != b.UserID || control.TokenID != b.TokenID || control.TokenFingerprint != b.TokenFingerprint {
		return paidlanequote.Quote{}, 0, errBillingLaneV1Owner
	}
	var owner billingLaneV1Owner
	if err := shared().Table("public.billing_finalizations").Where("request_id=?", s.owner.RequestID).Take(&owner).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	receipt, err := paidLaneV1ReceiptFromOwner(s.owner, owner, true)
	if err != nil || owner.State != "lane_dispatched_v1" || owner.ActualQuota != 0 {
		return paidlanequote.Quote{}, 0, errBillingLaneV1Owner
	}
	quote, err := paidlanequote.Decode(receipt.Quote)
	if err != nil || quote.OutboundDigest != s.outbound {
		return paidlanequote.Quote{}, 0, errBillingLaneV1Owner
	}
	var grant billingLaneV1Grant
	if err := fresh().Clauses(clause.Locking{Strength: "KEY SHARE"}).Table("public.billing_lane_grants_v1").
		Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Take(&grant).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	if !grant.valid() || !grant.Binding.same(b) || owner.SourceHeld <= 0 || grant.Held < owner.SourceHeld || grant.OpenRequests < 1 {
		return paidlanequote.Quote{}, 0, errBillingLaneV1Owner
	}
	var now int64
	if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	if err := billingLaneV1CheckKeyAuthority(user, token, grant, owner, authority, billingLaneV1KeyRequest{
		Source: billingLaneV1Source, ClientIP: s.clientIP, KeyFingerprint: b.TokenFingerprint, Model: quote.Model, Group: quote.Group,
	}, now); err != nil {
		return paidlanequote.Quote{}, 0, err
	}
	secondsLeft := grant.LeaseExpiresAt - now
	if token.ExpiredTime != -1 {
		secondsLeft = min(secondsLeft, token.ExpiredTime-now)
	}
	// Bound before Duration conversion; lease timestamps may span int64.
	secondsLeft = min(secondsLeft, 30)
	return quote, time.Duration(secondsLeft) * time.Second, nil
}
