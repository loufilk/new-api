package model

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	BillingHeld            = "held_v2"
	BillingDeliveryUnknown = "delivery_unknown_v2"
)

func sameBillingAuthorization(a, b BillingFinalization) bool {
	return a.RequestID == b.RequestID && a.UserID == b.UserID && a.Source == b.Source && a.TokenID == b.TokenID && subtle.ConstantTimeCompare([]byte(a.TokenFingerprint), []byte(b.TokenFingerprint)) == 1
}

// BillingReservationAttempt distinguishes the acknowledged result from the
// candidate prepared by this invocation. FreshInitialPrepared is not evidence
// of COMMIT: only the unique owner can decide whether its debit exists.
type BillingReservationAttempt struct {
	Applied              bool
	FreshInitialPrepared bool
	scopedChatFreshAck   *scopedChatFreshReservationAck
}

// ReserveBillingFinalization creates/extends only a live v2 hold. The callback
// must apply the source and original token and fill the exact resulting held
// amounts in this SAME transaction. A zero trusted hold still saves identity.
// Held/unknown rows are evidence for review, never a refund recovery queue.
// The attempt reports a fully prepared FRESH initial candidate before COMMIT,
// not a committed debit. It remains true on an uncertain COMMIT so that only
// this never-dispatched attempt may request a refund through the owner barrier.
// Replaying an existing owner never grants that failed-initial authority.
func ReserveBillingFinalization(ctx context.Context, authorization BillingFinalization, previous *BillingFinalization, target int, apply func(*gorm.DB, *BillingFinalization) error, inspect ...func(*gorm.DB, BillingFinalization) error) (BillingFinalization, BillingReservationAttempt, error) {
	return reserveBillingFinalization(ctx, authorization, previous, target, apply, nil, inspect...)
}

// ReserveBillingFinalizationWithAccountAdmission is the explicit wallet-only
// transaction unit. The runtime service selects it for its qualified ingress;
// it does not authorize upstream dispatch or enable the sealed Chat fixture.
// Selection must be made before billable work and must cover every writer for
// that account. A failure must not fall back to the unguarded exported API.
// The supplied policy is copied, and is revalidated against PG under the same
// original user lock as the held owner, source and original Key changes.
// Only the reviewed built-in wallet and original Key transaction body may be
// passed as apply. It must use this transaction exclusively and may neither
// close it, run external work, nor alter the session. This is not a sandbox
// for arbitrary funding implementations. Selected readback takes no callback.
func ReserveBillingFinalizationWithAccountAdmission(ctx context.Context, authorization BillingFinalization, previous *BillingFinalization, target int, expected BillingAccountAdmissionPolicy, apply func(*gorm.DB, *BillingFinalization) error) (BillingFinalization, BillingReservationAttempt, error) {
	if ctx == nil || ctx.Err() != nil || !expected.validForUser(authorization.UserID) ||
		authorization.Source != "wallet" || authorization.TokenID <= 0 || authorization.TokenFingerprint == "" ||
		target <= 0 || target > common.MaxQuota {
		return BillingFinalization{}, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
	}
	if previous != nil {
		copyOfPrevious := *previous
		previous = &copyOfPrevious
	}
	return reserveBillingFinalizationWithAdmission(ctx, authorization, previous, target, apply, nil, &expected, nil)
}

// The private sealed-fixture receiver remains dormant. The ordinary exported
// API passes nil here; optional runtime enrollment is checked independently in
// the shared transaction and cannot turn this receiver into dispatch authority.
func reserveBillingFinalization(ctx context.Context, authorization BillingFinalization, previous *BillingFinalization, target int, apply func(*gorm.DB, *BillingFinalization) error, receiver *scopedChatReservationReceiver, inspect ...func(*gorm.DB, BillingFinalization) error) (BillingFinalization, BillingReservationAttempt, error) {
	return reserveBillingFinalizationWithAdmission(ctx, authorization, previous, target, apply, receiver, nil, nil, inspect...)
}

func reserveBillingFinalizationWithAdmission(ctx context.Context, authorization BillingFinalization, previous *BillingFinalization, target int, apply func(*gorm.DB, *BillingFinalization) error, receiver *scopedChatReservationReceiver, admission *BillingAccountAdmissionPolicy, initialWallet *billingInitialWalletPlan, inspect ...func(*gorm.DB, BillingFinalization) error) (BillingFinalization, BillingReservationAttempt, error) {
	var result BillingFinalization
	runtime := billingAdmissionRuntimeState.Load()
	if runtime != nil && receiver != nil {
		return result, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
	}
	if admission != nil && (receiver != nil || len(inspect) != 0 ||
		!admission.validForUser(authorization.UserID) || authorization.Source != "wallet") {
		return result, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
	}
	if authorization.RequestID == "" || authorization.UserID <= 0 || target < 0 || target > common.MaxQuota || (apply == nil) == (initialWallet == nil) {
		return result, BillingReservationAttempt{}, errors.New("invalid billing reservation")
	}
	if initialWallet != nil && (previous != nil || admission == nil || receiver != nil || len(inspect) != 0 || target <= 0) {
		return result, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
	}
	// This writer owns only the ordinary source contracts. Reject an unknown
	// source before claiming a request, locking a wallet, or invoking callbacks;
	// no future funding owner may fall back to the ordinary wallet path.
	if authorization.Source != "wallet" && authorization.Source != "subscription" {
		return result, BillingReservationAttempt{}, billingRefundReviewError("receipt_invalid", "unsupported durable billing source")
	}
	attempt := BillingReservationAttempt{}
	publish := func(tx *gorm.DB, stored BillingFinalization) error {
		if runtime != nil && billingAdmissionRuntimeState.Load() != runtime {
			return ErrBillingAccountAdmissionUnavailable
		}
		if admission != nil {
			// The callback may stage amounts, never substitute another owner.
			if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || !sameBillingAuthorization(stored, authorization) {
				return ErrBillingAccountAdmissionUnavailable
			}
			// This also covers replay/no-increase branches. An old held receipt
			// is not fresh permission to bypass a revised or unavailable cap.
			if err := checkOrdinaryBillingAccountAdmissionTx(tx, stored, *admission); err != nil {
				return err
			}
			// The model's original held receipt is the entire selected readback.
			// No caller receives a mutable transaction after the final cap check,
			// including on a replay for which Applied remains false.
			result = stored
			return nil
		}
		for _, read := range inspect {
			if read != nil {
				if err := read(tx, stored); err != nil {
					return err
				}
			}
		}
		result = stored
		return nil
	}
	reservationDB, txCtx := DB, ctx
	var mainPool *sql.DB
	var opener *gorm.DB
	if admission != nil || runtime != nil {
		if ordinaryBillingAdmissionMainPool(reservationDB) == nil {
			return result, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
		}
		opener = reservationDB.Session(&gorm.Session{NewDB: true, Context: ctx})
		mainPool = ordinaryBillingAdmissionOpenerPool(reservationDB, opener)
		if mainPool == nil {
			return result, BillingReservationAttempt{}, ErrBillingAccountAdmissionUnavailable
		}
	}
	var phase *scopedChatReservationPhase
	if receiver != nil {
		if !receiver.begin(ctx, authorization, previous, target) {
			return result, BillingReservationAttempt{}, ErrScopedChatClaimConflict
		}
		var cancel context.CancelFunc
		var ok bool
		phase, cancel, ok = receiver.invocation.startReservation(ctx)
		if !ok {
			return result, BillingReservationAttempt{}, ErrScopedChatClaimUnavailable
		}
		defer cancel()
		reservationDB, txCtx = receiver.store.db, phase.ctx
	}
	if admission != nil {
		release, err := selectedWalletTransactions.acquire(ctx, authorization.UserID)
		if err != nil {
			return result, attempt, err
		}
		defer release()
	}
	// SQL timing starts after the local queue. End-to-end request timing still
	// includes that wait; it must not be reported as a pool or row-lock wait.
	timing := beginWalletLockTiming(reservationDB, authorization.Source, "reservation")
	if opener == nil {
		opener = reservationDB.WithContext(txCtx)
	}
	err := opener.Transaction(func(tx *gorm.DB) error {
		if admission != nil || runtime != nil {
			// Before the first owner claim, user lock, or wallet/Key mutation.
			if runtime != nil {
				// The epoch lock starts with the same native writer/session
				// qualification; do not issue that identical read twice here.
				if err := runtime.lock(tx); err != nil {
					return err
				}
			} else if err := qualifyOrdinaryBillingAdmissionWriterTx(tx, reservationDB, mainPool); err != nil {
				return err
			}
			if err := checkBillingAccountAdmissionCatalogTx(tx); err != nil {
				return err
			}
		}
		if receiver != nil {
			if err := receiver.store.checkTx(tx); err != nil {
				return err
			}
		}
		timing.enterTransaction()
		defer timing.leaveTransaction()
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		ownerTx := tx
		if admission != nil {
			ownerTx = tx.Table(ordinaryBillingAdmissionOwnerTable)
		}
		claim := authorization
		claim.State = "h:" + hex.EncodeToString(nonce[:])
		claim.PreConsumed = target
		if previous == nil {
			if err := ownerTx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&claim).Error; err != nil {
				return err
			}
		}
		var stored BillingFinalization
		lockedOwner := lockForUpdate(tx)
		if admission != nil {
			lockedOwner = tx.Table(ordinaryBillingAdmissionOwnerTable).Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if receiver != nil {
			lockedOwner = tx.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := lockedOwner.Where("request_id = ?", authorization.RequestID).First(&stored).Error; err != nil {
			return err
		}
		if !sameBillingAuthorization(stored, authorization) {
			return billingRefundReviewError("identity_mismatch", "billing reservation authorization mismatch")
		}
		userTx := tx
		if admission != nil {
			userTx = tx.Table(ordinaryBillingAdmissionUserTable)
		}
		var lockedUser *User
		if initialWallet != nil {
			// Only the fixed initial body may consume this complete locked row.
			// No caller-supplied funding callback receives or retains it.
			var err error
			lockedUser, err = timing.lockFinancialUserRecord(userTx, stored.UserID)
			if err != nil {
				return err
			}
		} else {
			if err := timing.lockFinancialUser(userTx, stored.UserID); err != nil {
				return err
			}
		}
		fresh := stored.State == claim.State
		// A selected, unchanged held receipt goes straight through identity
		// validation to publish: no callback, owner write or financial change can
		// occur between these points. Its final qualified policy+cap observation
		// under this user lock is also its fresh enrollment check. Positive
		// changes and all unselected paths retain the pre-callback observation.
		selectedReadback := admission != nil && !fresh && stored.State == BillingHeld &&
			((previous == nil && stored.PreConsumed == target) || (previous != nil && target <= stored.PreConsumed))
		if runtime != nil && !selectedReadback {
			// Re-read enrollment under the same financial-user lock. A request
			// observed before enrollment, a direct legacy constructor, or another
			// funding source cannot silently bypass the selected account's cap.
			policy, err := readBillingAdmissionRuntimePolicy(tx, stored.UserID)
			if err != nil || billingAdmissionRuntimeState.Load() != runtime ||
				(policy.Enabled && (admission == nil || policy != *admission)) ||
				(!policy.Enabled && admission != nil) {
				return ErrBillingAccountAdmissionUnavailable
			}
		}
		if receiver != nil {
			if err := lockScopedChatOriginalUserTx(tx, stored); err != nil {
				return err
			}
		}
		if !fresh {
			if stored.State != BillingHeld {
				return ErrBillingFinalized
			}
			if err := stored.validate(); err != nil {
				return err
			}
			if previous == nil {
				if stored.PreConsumed != target {
					return billingRefundReviewError("identity_mismatch", "billing reservation replay amount mismatch")
				}
				return publish(tx, stored)
			}
			if !sameBillingIdentity(stored, *previous) {
				return billingRefundReviewError("identity_mismatch", "billing reservation changed since last receipt")
			}
			if target <= stored.PreConsumed {
				return publish(tx, stored)
			}
		}
		if receiver != nil && !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
			return ErrScopedChatClaimUnavailable
		}
		if initialWallet != nil {
			if err := reserveInitialWalletTx(tx, lockedUser, &stored, target, initialWallet); err != nil {
				return err
			}
		} else {
			if err := apply(tx, &stored); err != nil {
				return err
			}
		}
		if admission != nil {
			if !sameBillingAuthorization(stored, authorization) {
				return ErrBillingAccountAdmissionUnavailable
			}
			// Changes by a funding callback are only staged until this same
			// session and owner have been revalidated.
			if err := qualifyOrdinaryBillingAdmissionWriterTx(tx, reservationDB, mainPool); err != nil {
				return err
			}
		}
		stored.PreConsumed, stored.State = target, BillingHeld
		if err := stored.validate(); err != nil {
			return err
		}
		// Reconstruct the table session after earlier GORM operations; a
		// chained Table handle retains its model and conflict clauses.
		writeOwner := tx
		if admission != nil {
			writeOwner = tx.Table(ordinaryBillingAdmissionOwnerTable)
		}
		if err := writeOwner.Save(&stored).Error; err != nil {
			return err
		}
		// Run after the original owner and both fund/Key changes are staged,
		// under the original financial-user lock. Refusal rolls back all of them.
		if receiver != nil && receiver.requireAccountAdmission {
			if err := checkScopedBillingAccountAdmissionTx(tx, stored); err != nil {
				return err
			}
		}
		if err := publish(tx, stored); err != nil {
			return err
		}
		if receiver != nil && (!common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || !phase.liveFor(receiver.invocation, ctx) || !receiver.store.writerAlive()) {
			return ErrScopedChatClaimUnavailable
		}
		attempt.Applied = true
		attempt.FreshInitialPrepared = fresh && previous == nil
		return nil
	})
	timing.finish(err)
	attempt.Applied = attempt.Applied && err == nil
	if receiver != nil && err == nil && previous == nil && attempt.Applied && attempt.FreshInitialPrepared {
		attempt.scopedChatFreshAck = newScopedChatFreshReservationAck(ctx, phase, reservationDB, result, receiver)
	}
	return result, attempt, err
}

// ReserveBillingTokenTx uses the original authorized token identity, and keeps
// the current credential's validity for a NEW positive hold. This check must
// not be reused in terminal settlement/refund: completed upstream work keeps
// its original token identity even after later revocation.
func ReserveBillingTokenTx(tx *gorm.DB, r *BillingFinalization, amount int, unlimited bool) error {
	if amount < 0 || amount > common.MaxQuota {
		return errors.New("invalid token reservation")
	}
	if r.TokenID == 0 || amount == 0 {
		return nil
	}
	var token Token
	if err := lockForUpdate(tx).First(&token, r.TokenID).Error; err != nil {
		return err
	}
	if token.UserId != r.UserID || subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(r.TokenFingerprint)) != 1 {
		return billingRefundReviewError("identity_mismatch", "billing reservation token identity mismatch")
	}
	// Do not trust the request's earlier cache snapshot for a new positive hold.
	// The transaction rolls back the wallet reservation on this error as well.
	if token.Status != common.TokenStatusEnabled ||
		token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp() {
		return ErrTokenInvalid
	}
	// Use the intersection of the original authorization and locked current
	// setting, so changing either direction cannot broaden an in-flight grant.
	if (!unlimited || !token.UnlimitedQuota) && token.RemainQuota < amount {
		return ErrBillingTokenInsufficient
	}
	return applyLockedTokenQuotaDeltaTx(tx, token, -amount)
}

var ErrBillingTokenInsufficient = errors.New("token quota is not enough")

// MarkBillingDeliveryUnknown freezes a hold after an ambiguous upstream send.
// It records no refund decision and cannot overwrite any winning terminal owner.
func MarkBillingDeliveryUnknown(ctx context.Context, receipt BillingFinalization) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stored BillingFinalization
		if err := lockForUpdate(tx).Where("request_id = ?", receipt.RequestID).First(&stored).Error; err != nil {
			return err
		}
		if !sameBillingIdentity(stored, receipt) {
			return billingRefundReviewError("identity_mismatch", "unknown delivery receipt mismatch")
		}
		if stored.State == BillingDeliveryUnknown {
			return nil
		}
		if stored.State != BillingHeld {
			return ErrBillingFinalized
		}
		return tx.Model(&stored).Updates(map[string]any{"state": BillingDeliveryUnknown, "last_error_code": "upstream_delivery_unknown", "last_error_class": billingRefundReview}).Error
	})
}

// ReadBillingReservation serializes with an in-flight reservation transaction.
// Only authorization is compared because an uncertain Reserve may have safely
// increased the exact held amounts in the committed row.
func ReadBillingReservation(ctx context.Context, authorization BillingFinalization, inspect ...func(*gorm.DB, BillingFinalization) error) (*BillingFinalization, error) {
	if ctx == nil {
		return nil, errors.New("billing reservation readback context is nil")
	}
	if authorization.Source == "wallet" {
		// A failed reserve may need this locked original-owner readback before
		// requesting a refund. Keep those user-lock waiters out of the pool as
		// well; refund/settlement intent writers themselves never join the gate.
		if authorization.UserID <= 0 {
			return nil, billingRefundReviewError("receipt_invalid", "invalid billing readback user")
		}
		release, err := selectedWalletTransactions.acquire(ctx, authorization.UserID)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	var stored BillingFinalization
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("request_id = ?", authorization.RequestID).First(&stored).Error; err != nil {
			return err
		}
		if !sameBillingAuthorization(stored, authorization) {
			return billingRefundReviewError("identity_mismatch", "billing reservation authorization mismatch")
		}
		if err := stored.validate(); err != nil {
			return err
		}
		if err := LockFinancialUserTx(tx, stored.UserID); err != nil {
			return err
		}
		for _, read := range inspect {
			if read != nil {
				if err := read(tx, stored); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &stored, nil
}

// RecordInitialReservationRefundFailure records review metadata only. It never
// authorizes a refund, changes a terminal owner, or turns all held rows into a
// recovery queue. If the database is unavailable, the caller must also emit the
// request-correlated error; process death before this write remains a review gap.
func RecordInitialReservationRefundFailure(ctx context.Context, receipt BillingFinalization) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stored BillingFinalization
		if err := lockForUpdate(tx).Where("request_id = ?", receipt.RequestID).First(&stored).Error; err != nil {
			return err
		}
		if !sameBillingIdentity(stored, receipt) {
			return billingRefundReviewError("identity_mismatch", "failed initial reservation receipt mismatch")
		}
		if stored.State != BillingHeld {
			return nil
		}
		now := common.GetTimestamp()
		updates := map[string]any{
			"last_error_code": "initial_refund_unconfirmed", "last_error_class": billingRefundReview,
			"last_attempt_at": now, "escalated_at": now, "attempts": stored.Attempts + 1,
		}
		if stored.FirstFailedAt == 0 {
			updates["first_failed_at"] = now
			updates["first_error_code"] = "initial_refund_unconfirmed"
			updates["first_error_class"] = billingRefundReview
		}
		return tx.Model(&stored).Updates(updates).Error
	})
}
