package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/internal/paidlanestream"
	"gorm.io/gorm"
)

const billingLaneV1AllocatorMax = 8

var errBillingLaneV1AllocationUnavailable = errors.New("no qualified prefunded lane has request capacity")

// A fixed, small set of already-funded original grants. This is not a wallet
// fallback, automatic minting, cached financial authority or a runtime factory.
// Selection observations only reduce futile attempts: the original Reserve
// still rechecks every financial/authorization predicate in its own transaction.
type paidLaneV1LoopbackAllocator struct {
	store     *PaidLaneV1Store
	grants    []PaidLaneV1GrantRef
	transport *paidLaneV1LoopbackSSETransport
}

func newPaidLaneV1LoopbackAllocator(store *PaidLaneV1Store, grants []PaidLaneV1GrantRef, transport *paidLaneV1LoopbackSSETransport) (*paidLaneV1LoopbackAllocator, error) {
	if store == nil || !store.cap.isolatedFixture || transport == nil || transport.client == nil || len(grants) < 1 || len(grants) > billingLaneV1AllocatorMax {
		return nil, errBillingLaneV1Sealed
	}
	first := grants[0].binding()
	seen := make(map[string]bool, len(grants))
	for _, ref := range grants {
		b := ref.binding()
		if !b.valid() || b.UserID != first.UserID || b.TokenID != first.TokenID || b.TokenFingerprint != first.TokenFingerprint ||
			b.TokenRevision != first.TokenRevision || b.UserAuthVersion != first.UserAuthVersion || b.UserRevision != first.UserRevision || seen[b.LaneID] {
			return nil, errBillingLaneV1Owner
		}
		seen[b.LaneID] = true
	}
	return &paidLaneV1LoopbackAllocator{store: store, grants: slices.Clone(grants), transport: transport}, nil
}

func (a *paidLaneV1LoopbackAllocator) reserveSSE(ctx context.Context, requestID string, quote paidlanequote.Quote, body []byte, held int, clientIP string) (PaidLaneV1Receipt, error) {
	if a == nil || a.store == nil || a.transport == nil || !billingLaneV1ID.MatchString(requestID) {
		return PaidLaneV1Receipt{}, errBillingLaneV1Sealed
	}
	if err := a.store.validateDatabase(ctx); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	shape, err := paidlanestream.DecodeRequest(body)
	if err != nil || quote.OutboundDigest != sha256.Sum256(body) || quote.Model != shape.Model || quote.OutputLimit != shape.OutputLimit {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	raw, digest, err := paidlanequote.Canonical(quote)
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	makeRef := func(b billingLaneV1Binding) PaidLaneV1OwnerRef {
		return PaidLaneV1OwnerRef{RequestID: requestID, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation,
			UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision,
			UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, QuoteDigest: digest, Reserved: held}
	}
	// Read the global original ID before considering another candidate. An
	// ambiguous previous Reserve or a concurrent winner can never be relabeled
	// onto another grant; INSERT's global uniqueness remains the final arbiter.
	var original billingLaneV1Owner
	found := false
	err = a.store.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, a.store.cap); err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_finalizations").Where("request_id=?", requestID).Take(&original).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		found = err == nil
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if found {
		for _, grant := range a.grants {
			ref := makeRef(grant.binding())
			if original.matches(grant.binding()) {
				if _, err := paidLaneV1ReceiptFromOwner(ref, original, true); err != nil {
					return PaidLaneV1Receipt{}, err
				}
				if err := a.transport.checkHold(ref, quote, body); err != nil {
					return PaidLaneV1Receipt{}, err
				}
				return a.store.Reserve(ctx, ref, raw, clientIP)
			}
		}
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	for _, selected := range a.grants {
		ref := makeRef(selected.binding())
		if err := a.transport.checkHold(ref, quote, body); err != nil {
			return PaidLaneV1Receipt{}, err
		}
		eligible := false
		err := a.store.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
			if err := requireBillingLaneV1OwnerFixtureTx(tx, a.store.cap); err != nil {
				return err
			}
			if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
				return err
			}
			fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
			var grant billingLaneV1Grant
			if err := fresh().Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Take(&grant).Error; err != nil {
				return err
			}
			if !grant.valid() || !grant.Binding.same(ref.binding()) {
				return errBillingLaneV1Owner
			}
			var now int64
			if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
				return err
			}
			if !grant.liveAt(now) || grant.PaidAvailable < held || grant.KeyAvailable < held {
				return nil
			}
			var count int64
			if err := fresh().Raw(`SELECT count(*) FROM (SELECT 1 FROM public.billing_finalizations
			 WHERE lane_id_v1=? AND lane_epoch_v1=? LIMIT 4097) AS original_history`, ref.LaneID, ref.Epoch).Scan(&count).Error; err != nil {
				return err
			}
			if count < 0 || count > billingLaneV1OwnerCapacity {
				return errBillingLaneV1Owner
			}
			eligible = count < billingLaneV1OwnerCapacity
			return nil
		})
		if err != nil {
			return PaidLaneV1Receipt{}, err
		}
		if eligible {
			// At most one Reserve per invocation. A last-slot race, any SQL error
			// or unknown COMMIT is returned unchanged, never retried on a peer.
			return a.store.Reserve(ctx, ref, raw, clientIP)
		}
	}
	if err := ctx.Err(); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	return PaidLaneV1Receipt{}, errBillingLaneV1AllocationUnavailable
}
