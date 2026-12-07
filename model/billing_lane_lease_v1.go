package model

import (
	"crypto/subtle"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Pure renewal spec: the previous deadline is a compare-and-swap token. The
// original epoch, holder, Key and authorization snapshots are never refreshed.
// A lease that expired, or any stopped generation, cannot be resurrected.
func planBillingLaneV1Renew(g billingLaneV1Grant, b billingLaneV1Binding, previous, next, databaseNow int64) (billingLaneV1Grant, error) {
	if !g.liveAt(databaseNow) || !g.Binding.same(b) || previous <= 0 || next <= previous {
		return g, errBillingLaneV1Plan
	}
	if g.LeaseExpiresAt == next {
		return g, nil // acknowledged same-deadline replay, not permission to send
	}
	if g.LeaseExpiresAt != previous || next <= databaseNow {
		return g, errBillingLaneV1Plan
	}
	g.LeaseExpiresAt = next
	return g, nil
}

func (b billingLaneV1Binding) same(other billingLaneV1Binding) bool {
	return b.valid() && other.valid() && b.LaneID == other.LaneID && b.Epoch == other.Epoch &&
		b.Generation == other.Generation && b.UserID == other.UserID && b.TokenID == other.TokenID &&
		b.TokenRevision == other.TokenRevision && b.UserAuthVersion == other.UserAuthVersion &&
		b.UserRevision == other.UserRevision &&
		subtle.ConstantTimeCompare([]byte(b.TokenFingerprint), []byte(other.TokenFingerprint)) == 1
}

// These persistence primitives can change only control metadata on an existing
// grant. There is intentionally no insert/funding/dispatch/settlement adapter.
// They require an explicit caller-owned PostgreSQL transaction, and are not
// called by production code. The empty grant table remains CHECK(false) sealed.
func lockBillingLaneV1GrantTx(tx *gorm.DB, b billingLaneV1Binding) (billingLaneV1Grant, error) {
	var g billingLaneV1Grant
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil ||
		tx.Dialector.Name() != "postgres" || tx.DryRun || !b.valid() {
		return g, errBillingLaneV1Owner
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return g, errBillingLaneV1Owner
	}
	// This primitive validates its own PG transaction; the generic helper keys
	// off the global main DB and may suppress locks for a separate PG handle.
	// Identity columns are immutable. NO KEY UPDATE is compatible with the
	// fresh request FK KEY SHARE, preventing a lock-upgrade deadlock.
	if err := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Table("public.billing_lane_grants_v1").
		Where("lane_id = ? AND funding_epoch = ?", b.LaneID, b.Epoch).Take(&g).Error; err != nil {
		return g, err
	}
	if !g.valid() || !g.Binding.same(b) {
		return billingLaneV1Grant{}, errBillingLaneV1Owner
	}
	return g, nil
}

// DB time is read AFTER acquiring the row lock. The UPDATE and its trigger
// recheck the wall clock again, preventing a waiter from renewing using a
// transaction-start timestamp that was captured before the lease expired.
func renewBillingLaneV1LeaseTx(tx *gorm.DB, b billingLaneV1Binding, previous, next int64) (billingLaneV1Grant, error) {
	g, err := lockBillingLaneV1GrantTx(tx, b)
	if err != nil {
		return g, err
	}
	var databaseNow int64
	if err = tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&databaseNow).Error; err != nil {
		return g, err
	}
	planned, err := planBillingLaneV1Renew(g, b, previous, next, databaseNow)
	if err != nil || planned.LeaseExpiresAt == g.LeaseExpiresAt {
		return g, err
	}
	result := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").
		Where("lane_id = ? AND funding_epoch = ? AND holder_generation = ? AND phase = 'open' AND lease_expires_at = ? AND lease_expires_at > floor(extract(epoch FROM clock_timestamp()))::bigint", b.LaneID, b.Epoch, b.Generation, previous).
		Update("lease_expires_at", next)
	if result.Error != nil {
		return g, result.Error
	}
	if result.RowsAffected != 1 {
		return g, errBillingLaneV1Plan
	}
	return planned, nil // prepared in caller transaction, NOT evidence of COMMIT
}

// Revocation must stop ALL grants bound to the original Key within the future
// authorization writer's transaction. This is only the exact-single-grant
// primitive: it does not claim the enumeration or writer integration exists.
// It never clears held funds, credits a wallet, deletes evidence or replaces a Key.
func stopBillingLaneV1GrantTx(tx *gorm.DB, b billingLaneV1Binding) (billingLaneV1Grant, error) {
	if _, err := billingLaneV1GuardDB(tx); err != nil || !b.valid() {
		return billingLaneV1Grant{}, errBillingLaneV1Owner
	}
	// Final transport holds control SHARE, independently of the money row.
	// Stop/revocation must acquire this fence before locking the grant, while
	// ordinary same-generation reserve/settle never need an exclusive control.
	var control billingLaneV1Control
	if err := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
		Table("public.billing_lane_controls_v1").Where("lane_id=?", b.LaneID).Take(&control).Error; err != nil {
		return billingLaneV1Grant{}, err
	}
	if control.UserID != b.UserID || control.TokenID != b.TokenID || control.TokenFingerprint != b.TokenFingerprint ||
		control.LastEpoch < b.Epoch || control.LastGeneration < b.Generation {
		return billingLaneV1Grant{}, errBillingLaneV1Owner
	}
	g, err := lockBillingLaneV1GrantTx(tx, b)
	if err != nil {
		return g, err
	}
	planned, err := planBillingLaneV1Stop(g)
	if err != nil || planned.Phase == g.Phase {
		return g, err
	}
	if control.LastEpoch != b.Epoch || control.LastGeneration != b.Generation {
		return g, errBillingLaneV1Owner
	}
	result := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").
		Where("lane_id = ? AND funding_epoch = ? AND holder_generation = ? AND phase = 'open'", b.LaneID, b.Epoch, b.Generation).
		Update("phase", "stopped")
	if result.Error != nil {
		return g, result.Error
	}
	if result.RowsAffected != 1 {
		return g, errBillingLaneV1Plan
	}
	return planned, nil
}
