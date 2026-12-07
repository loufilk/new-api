package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// An unpublished receiver joins one checked ingress/route/price invocation to
// its original reserve call. There is deliberately NO constructor or product
// caller yet: a DTO, held-row readback or public attempt flags cannot create it.
// The eventual issuer must observe the genuine same invocation, not accept a
// caller's claimed body, price or route. Test-only receivers prove mechanics,
// never authentication or provider-bound certification.
type scopedChatReservationReceiver struct {
	invocation     *scopedChatInvocation
	store          *ScopedChatClaimStore
	authorization  BillingFinalization
	target         int
	binding        scopedChatClaimBinding
	reserveStarted atomic.Bool
	// Explicit selected-writer policy; ordinary and existing QA receivers stay off.
	requireAccountAdmission bool
}

// This comparable snapshot binds every claim input except the financial
// shares, which only the original atomic hold can determine after reservation.
type scopedChatClaimBinding struct {
	requestID, clientIP                      string
	tokenRevision, userRevision, authVersion int64
	quoteJSON, recoveryJSON, targetDigest    string
}

func scopedChatBinding(in ScopedChatClaimInput) (scopedChatClaimBinding, error) {
	quote, _, err := paidlanequote.Canonical(in.Quote)
	if err != nil || len(quote) > 8192 || in.TargetDigest == [sha256.Size]byte{} ||
		in.TokenRevision <= 0 || in.UserRevision <= 0 || in.UserAuthVersion <= 0 {
		return scopedChatClaimBinding{}, ErrScopedChatClaimConflict
	}
	recovery, err := common.Marshal(in.Recovery)
	if err != nil || len(recovery) > 1024 {
		return scopedChatClaimBinding{}, ErrScopedChatClaimConflict
	}
	return scopedChatClaimBinding{requestID: in.Owner.RequestID, clientIP: in.ClientIP,
		tokenRevision: in.TokenRevision, userRevision: in.UserRevision, authVersion: in.UserAuthVersion,
		quoteJSON: string(quote), recoveryJSON: string(recovery), targetDigest: hex.EncodeToString(in.TargetDigest[:])}, nil
}

func (r *scopedChatReservationReceiver) sameInvocation(ingress context.Context) bool {
	return r != nil && r.invocation.matches(ingress)
}

func (r *scopedChatReservationReceiver) begin(ctx context.Context, authorization BillingFinalization, previous *BillingFinalization, target int) bool {
	return r.sameInvocation(ctx) && common.UsingMainDatabase(common.DatabaseTypePostgreSQL) &&
		r.store != nil && r.store.validate(ctx) == nil &&
		previous == nil && target > 0 && target == r.target && authorization.Source == "wallet" && authorization.TokenID > 0 && len(authorization.TokenFingerprint) == 64 &&
		sameBillingAuthorization(authorization, r.authorization) &&
		r.binding.requestID == authorization.RequestID && r.reserveStarted.CompareAndSwap(false, true)
}

// Issued only by the actual original writer after successful outer native PG
// COMMIT to its private receiver. Ordinary ReserveBillingFinalization always
// passes nil and does not hash, allocate or mint a scoped acknowledgment.
type scopedChatFreshReservationAck struct {
	pool        *sql.DB
	ownerDigest string
	receiver    *scopedChatReservationReceiver
	claimed     atomic.Bool
}

func newScopedChatFreshReservationAck(ctx context.Context, phase *scopedChatReservationPhase, db *gorm.DB, owner BillingFinalization, receiver *scopedChatReservationReceiver) *scopedChatFreshReservationAck {
	if receiver == nil || !phase.liveFor(receiver.invocation, ctx) || !receiver.reserveStarted.Load() || receiver.store == nil ||
		receiver.store.validate(ctx) != nil || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || db != receiver.store.db ||
		db == nil || db.Config == nil || db.Statement == nil || db.Dialector == nil || db.Dialector.Name() != "postgres" ||
		db.DryRun || db.Error != nil || db.DisableNestedTransaction || owner.State != BillingHeld ||
		!sameBillingAuthorization(owner, receiver.authorization) || owner.SourceHeld != receiver.target || owner.TokenHeld != receiver.target || owner.PreConsumed != receiver.target {
		return nil
	}
	pool, ok := db.Statement.ConnPool.(*sql.DB)
	if !ok || pool == nil {
		return nil
	}
	digest, err := scopedChatOwnerDigest(owner)
	if err != nil {
		return nil
	}
	return &scopedChatFreshReservationAck{pool: pool, ownerDigest: digest, receiver: receiver}
}

func (a *scopedChatFreshReservationAck) consume(ctx context.Context, store *ScopedChatClaimStore, in ScopedChatClaimInput) bool {
	// An unrelated invocation cannot consume another request's ACK. Once the
	// exact private receiver is established, burn BEFORE validating mutable
	// claim input, current writer status or any database operation. A rejected
	// attempt by this receiver is not reusable with corrected fields.
	if a == nil || a.receiver == nil || !a.receiver.sameInvocation(ctx) || a.receiver.store != store {
		return false
	}
	if !a.claimed.CompareAndSwap(false, true) || store == nil || store.db == nil || store.db.Statement == nil || a.pool != store.db.Statement.ConnPool {
		return false
	}
	ownerDigest, err := scopedChatOwnerDigest(in.Owner)
	if err != nil || a.ownerDigest != ownerDigest {
		return false
	}
	binding, err := scopedChatBinding(in)
	return err == nil && binding == a.receiver.binding
}

// Original wallet callbacks still consult the process database-type global.
// That value has public setters, so it is NOT an immutable request proof. The
// scoped path rejects incompatible mode and explicitly takes the original user
// lock on the pinned native PG transaction before callbacks. Do NOT pre-lock
// the Key here: original callbacks acquire funding rows first, then the Key.
// Key callback global-mode dependence remains an activation HOLD; a mode
// check is not proof that arbitrary callback code cannot mutate that global.
func lockScopedChatOriginalUserTx(tx *gorm.DB, owner BillingFinalization) error {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || tx == nil || tx.Dialector == nil || tx.Dialector.Name() != "postgres" ||
		tx.Statement == nil || owner.Source != "wallet" || owner.UserID <= 0 || owner.TokenID <= 0 {
		return ErrScopedChatClaimUnavailable
	}
	if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
		return ErrScopedChatClaimUnavailable
	}
	var user User
	if err := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.users").
		Select("id").Where("id=?", owner.UserID).Take(&user).Error; err != nil {
		return err
	}
	return nil
}
