package model

import (
	"crypto/sha256"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func requireBillingLaneV1OwnerFixtureTx(tx *gorm.DB, cap billingLaneV1LabCapability) error {
	if !cap.isolatedFixture || tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil ||
		tx.Dialector.Name() != "postgres" || tx.DryRun || tx.Error != nil || tx.DisableNestedTransaction || common.RedisEnabled {
		return errBillingLaneV1Sealed
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return errBillingLaneV1Sealed
	}
	var isolated bool
	if err := tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT left(current_database(),20) = 'newapi_lane_fixture_' AND coalesce(current_setting('lane_v1.fixture_mode',true),'')='isolated'").Scan(&isolated).Error; err != nil {
		return err
	}
	if !isolated {
		return errBillingLaneV1Sealed
	}
	return nil
}

// reserveBillingLaneV1OwnerTx is a lab seam, not a registered request ingress.
// The model verifies the frozen quote's shape and digest, not a proven upper
// bound on input tokens or live upstream entitlement. Neither a fresh result
// nor an exact replay is a send permit or evidence of the caller's COMMIT.
func reserveBillingLaneV1OwnerTx(tx *gorm.DB, cap billingLaneV1LabCapability, b billingLaneV1Binding, requestID string, reserved int, quoteRaw []byte, quoteDigest [sha256.Size]byte, clientIP string) (billingLaneV1Owner, bool, error) {
	var stored billingLaneV1Owner
	if err := requireBillingLaneV1AuthorityTx(tx, cap); err != nil {
		return stored, false, err
	}
	if !b.valid() || !billingLaneV1ID.MatchString(requestID) || reserved < 1 || reserved > common.MaxQuota {
		return stored, false, errBillingLaneV1Owner
	}
	canonical, hash, err := paidlanequote.Canonicalize(quoteRaw)
	if err != nil || hash != quoteDigest {
		return stored, false, errBillingLaneV1Owner
	}
	quote, err := paidlanequote.Decode(canonical)
	if err != nil {
		return stored, false, errBillingLaneV1Owner
	}
	replayed := false
	err = withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		// Shared namespace fence before any request owner or grant row lock.
		// Fresh admission checks the original quote against it; an exact replay
		// below never re-prices, re-authorizes a send, or mutates the grant.
		authority, err := lockBillingLaneV1GroupAuthorityForCapabilityTx(inner, cap)
		if err != nil {
			return err
		}
		// One global request key shared with ordinary billing. This is not the
		// ordinary claimant: its private building state and wallet validation
		// cannot represent a lane owner. Use fresh INSERT outcome, not a SELECT
		// on absence, as the only authority to atomically change the grant.
		values := map[string]any{
			"request_id": requestID, "source": billingLaneV1Source, "state": "lane_held_v1",
			"user_id": b.UserID, "token_id": b.TokenID, "token_fingerprint": b.TokenFingerprint,
			"source_held": reserved, "token_held": reserved, "pre_consumed": reserved, "paid": reserved,
			"bonus": 0, "reward": 0, "actual_quota": 0, "subscription_id": 0, "subscription_period": 0,
			"task_id": 0, "task_public_id": "", "attempts": 0, "settlement_recovery": "", "next_retry_at": 0, "settlement_log_retry_at": 0,
			"lane_id_v1": b.LaneID, "lane_epoch_v1": b.Epoch, "lane_generation_v1": b.Generation,
			"lane_token_revision_v1": b.TokenRevision, "lane_user_auth_version_v1": b.UserAuthVersion, "lane_user_revision_v1": b.UserRevision,
			"lane_quote_v1": gorm.Expr("CAST(? AS jsonb)", string(canonical)),
			"created_at":    gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint"),
			"updated_at":    gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint"),
		}
		ins := fresh().Table("public.billing_finalizations").Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true,
		}).Create(values)
		if ins.Error != nil {
			return classifyBillingLaneV1OwnerCapacityError(ins.Error)
		}
		if ins.RowsAffected != 0 && ins.RowsAffected != 1 {
			return errBillingLaneV1Owner
		}
		stored, err = lockBillingLaneV1OwnerTx(inner, requestID, b)
		if err != nil {
			return err // ordinary owner or changed binding can never fall through
		}
		// JSONB rewrites key order/spacing. Compare canonical, independently
		// verified identities, not the raw bytes scanned from PostgreSQL.
		_, storedHash, err := paidlanequote.Canonicalize(stored.Quote)
		if err != nil || storedHash != hash || stored.SourceHeld != reserved {
			return errBillingLaneV1Owner
		}
		if ins.RowsAffected == 0 {
			replayed = true
			return nil // even a stopped or settled exact owner is read-only here
		}
		// The INSERT's immediate FK may already have taken KEY SHARE on this
		// grant. NO KEY UPDATE permits concurrent FK checks without converting
		// two KEY SHARE holders into conflicting FOR UPDATE upgrades. This write
		// NEVER changes the immutable grant key or authorization identity.
		var g billingLaneV1Grant
		if err = fresh().Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Table("public.billing_lane_grants_v1").
			Where("lane_id = ? AND funding_epoch = ?", b.LaneID, b.Epoch).Take(&g).Error; err != nil {
			return err
		}
		if !g.valid() || !g.Binding.same(b) {
			return errBillingLaneV1Owner
		}
		var user User
		var token Token
		// Do not lock any root row after the grant. In a future runtime, correct
		// snapshots additionally require EVERY scope writer to take the grant
		// fence in its own transaction; the isolated fixture cannot prove that.
		if err = fresh().First(&user, b.UserID).Error; err != nil {
			return err
		}
		if err = fresh().First(&token, b.TokenID).Error; err != nil {
			return err
		}
		var now int64
		if err = fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		budget, err := billingLaneV1CurrentKeyBudget(user, token, g, stored, authority, billingLaneV1KeyRequest{
			Source: billingLaneV1Source, ClientIP: clientIP, KeyFingerprint: b.TokenFingerprint,
			Model: quote.Model, Group: quote.Group,
		}, now)
		if err != nil || budget < reserved {
			return errBillingLaneV1Owner
		}
		planned, err := planBillingLaneV1Reserve(g, stored, now)
		if err != nil {
			return err
		}
		// Recheck the database clock in the actual write, not only a pre-lock
		// timestamp. A failed predicate rolls back the original common owner.
		changed := fresh().Table("public.billing_lane_grants_v1").
			Where("lane_id = ? AND funding_epoch = ? AND holder_generation = ? AND phase = 'open' AND lease_expires_at = ?", b.LaneID, b.Epoch, b.Generation, g.LeaseExpiresAt).
			Where("lease_expires_at > floor(extract(epoch FROM clock_timestamp()))::bigint").
			Where("paid_available = ? AND key_available = ? AND held = ? AND open_requests = ?", g.PaidAvailable, g.KeyAvailable, g.Held, g.OpenRequests).
			Updates(map[string]any{"paid_available": planned.PaidAvailable, "key_available": planned.KeyAvailable,
				"held": planned.Held, "open_requests": planned.OpenRequests})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		return nil
	})
	if err != nil {
		return billingLaneV1Owner{}, false, err
	}
	return stored, replayed, nil
}
