package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// AdvanceBillingModeAccounts is control-plane work. It visits a bounded batch
// ordered by its last observation; hot accounts keep admitting in their old
// mode. A Redis prepare succeeds only at zero registered requests AND events.
// PG obligations are then checked while that account alone is closed. The PG
// generation commits before publication; a crash at either boundary is resumed
// from the durable row, never guessed from an expired lease.
func AdvanceBillingModeAccounts(ctx context.Context, limit int) error {
	r := activeBillingModeGate.Load()
	if r == nil || ctx == nil || ctx.Err() != nil {
		return ErrBillingModeGateUnavailable
	}
	limit = min(max(limit, 1), 128)
	target, err := GetBillingModeControl(ctx)
	if err != nil {
		return err
	}
	_, clusterReady, err := GetBillingModeNodes(ctx, target)
	if err != nil {
		return err
	}
	var accounts []BillingModeAccount
	query := r.db.WithContext(ctx).Where("effective_mode <> ? OR applied_revision < ? OR phase <> ?", target.TargetMode, target.Revision, "active")
	if !clusterReady {
		// A worker can exit after Redis prepare but before its PG transaction
		// commits, leaving no PG phase marker. Visit a bounded rotating page of
		// all enrolled accounts to reopen only their authoritative OLD mode.
		query = r.db.WithContext(ctx).Where("user_id > ?", r.recoveryCursor.Load()).Order("user_id")
	} else {
		query = query.Order("updated_at, user_id")
	}
	if err := query.Limit(limit).Find(&accounts).Error; err != nil {
		return err
	}
	if !clusterReady {
		if len(accounts) == 0 {
			r.recoveryCursor.Store(0)
			return nil
		}
		r.recoveryCursor.Store(int64(accounts[len(accounts)-1].UserID))
	}
	if target.TargetMode != common.BillingModeStrict && target.TargetMode != common.BillingModeSpeedFirst || target.Revision < 0 {
		return ErrBillingModeControlInvalid
	}
	var failures []error
	for _, account := range accounts {
		bounded, cancel := context.WithTimeout(ctx, time.Second)
		err := r.advance(bounded, account.UserID, target, clusterReady)
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (r *billingModeGateRuntime) advance(ctx context.Context, userID int, target BillingModeControl, allowSwitch bool) error {
	var stored BillingModeAccount
	var token string
	var publish, resume, retained bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&stored, userID).Error; err != nil {
			return err
		}
		// A prior COMMIT may have won even when its worker saw an error. Finish
		// that exact durable generation before considering a newer target.
		if stored.Phase == "publishing_retained" {
			retained = true
			return nil
		}
		if stored.Phase == "publishing" {
			publish, token = true, stored.TransitionToken
			return nil
		}
		state, err := r.operate(ctx, stored, "peek")
		if err != nil {
			stored.Phase, stored.Blocker = "blocked", state.Reason
			if stored.Blocker == "" {
				stored.Blocker = "redis_unavailable"
			}
			return tx.Model(&stored).Updates(map[string]any{"phase": stored.Phase, "blocker": stored.Blocker, "updated_at": time.Now().Unix()}).Error
		}
		if state.Generation != stored.Generation || state.Mode != stored.EffectiveMode {
			return tx.Model(&stored).Updates(map[string]any{"phase": "blocked", "blocker": "gate_generation_changed", "updated_at": time.Now().Unix()}).Error
		}
		if !allowSwitch {
			if state.Phase != "checking" {
				return nil
			}
			token, err = billingModeNonce()
			if err != nil {
				return err
			}
			state, err = r.operate(ctx, stored, "prepare_retained", stored.EffectiveMode, stored.Generation, token)
			if err != nil {
				return err
			}
			if state.Code == 0 {
				resume = true
			}
			return nil
		}
		if target.Revision < stored.AppliedRevision || target.Revision < stored.TargetRevision {
			return nil
		}
		var eventBlocker string
		if state.Pending > 0 {
			// A successful charge may have lost its Redis cleanup reply before
			// the stream was ACKed. Only an exact durable receipt may release
			// that leftover member; HTTP/unknown owners are never inferred here.
			eventBlocker, err = r.reconcileCommittedEvents(ctx, tx, stored)
			if err != nil {
				return err
			}
			state, err = r.operate(ctx, stored, "peek")
			if err != nil {
				return err
			}
		}
		updates := map[string]any{"target_mode": target.TargetMode, "target_revision": target.Revision,
			"active_requests": state.Requests, "pending_events": state.Pending, "unknown_requests": state.Unknown,
			"updated_at": time.Now().Unix()}
		if eventBlocker != "" {
			updates["phase"], updates["blocker"] = "blocked", eventBlocker
			return tx.Model(&stored).Updates(updates).Error
		}
		// A previously observed unregistered hold is unknown responsibility, not
		// evidence that can disappear when the speed hold's TTL elapses.
		if stored.Blocker == "untracked_speed_hold" {
			updates["phase"], updates["blocker"] = "blocked", stored.Blocker
			return tx.Model(&stored).Updates(updates).Error
		}
		needsRetention := state.Requests > 0 || state.Unknown > 0
		if target.RetainStrict && target.TargetMode == common.BillingModeSpeedFirst && stored.EffectiveMode == common.BillingModeStrict && !needsRetention {
			blocker, err := billingModeOutstandingPG(ctx, tx, userID)
			if err != nil {
				return err
			}
			needsRetention = blocker != ""
		}
		if target.RetainStrict && target.TargetMode == common.BillingModeSpeedFirst && stored.EffectiveMode == common.BillingModeStrict && state.Pending == 0 && needsRetention {
			if stored.Generation >= common.MaxWalletQuota {
				return ErrBillingModeGateUnavailable
			}
			token, err = billingModeNonce()
			if err != nil {
				return err
			}
			state, err = r.operate(ctx, stored, "prepare_retained", stored.EffectiveMode, stored.Generation, token)
			if err != nil {
				return err
			}
			if state.Code != 0 {
				return ErrBillingModeGateUnavailable
			}
			generation := BillingModeRetiredGeneration{UserID: userID, Generation: stored.Generation,
				Mode: stored.EffectiveMode, NextGeneration: stored.Generation + 1, TargetRevision: target.Revision,
				GateNonce: stored.GateNonce, TransitionToken: token, RequestsAtHandover: state.Requests, UnknownAtHandover: state.Unknown}
			if err := tx.Create(&generation).Error; err != nil {
				return err
			}
			stored.EffectiveMode, stored.Generation = common.BillingModeSpeedFirst, stored.Generation+1
			stored.TransitionToken, stored.Phase = token, "publishing_retained"
			updates["effective_mode"], updates["generation"], updates["applied_revision"] = stored.EffectiveMode, stored.Generation, target.Revision
			updates["phase"], updates["blocker"], updates["transition_token"] = stored.Phase, "publication_pending", token
			retained = true
			return tx.Model(&stored).Updates(updates).Error
		}
		if state.Unknown != 0 {
			updates["phase"], updates["blocker"] = "blocked", "request_outcome_unknown"
			return tx.Model(&stored).Updates(updates).Error
		}
		if stored.EffectiveMode == target.TargetMode && state.Phase == "active" {
			updates["phase"], updates["blocker"], updates["applied_revision"] = "active", "", target.Revision
			return tx.Model(&stored).Updates(updates).Error
		}
		if state.Requests != 0 || state.Pending != 0 {
			updates["phase"], updates["blocker"] = "waiting", "active_requests"
			if state.Pending != 0 {
				updates["blocker"] = "speed_settlement_pending"
			}
			// No prepare: unrelated new requests on this busy account continue
			// using the same mode and extend the natural drain interval.
			return tx.Model(&stored).Updates(updates).Error
		}
		token, err = billingModeNonce()
		if err != nil {
			return err
		}
		state, err = r.operate(ctx, stored, "prepare", stored.EffectiveMode, stored.Generation, token)
		if err != nil {
			return err
		}
		if state.Code != 0 {
			updates["phase"], updates["blocker"] = "waiting", state.Reason
			updates["active_requests"], updates["pending_events"], updates["unknown_requests"] = state.Requests, state.Pending, state.Unknown
			return tx.Model(&stored).Updates(updates).Error
		}
		resume = true
		if stored.EffectiveMode == target.TargetMode {
			// Recovery of a closed old generation after a failed PG transaction
			// or a cancelled target does not need to invent a mode change.
			updates["phase"], updates["blocker"], updates["applied_revision"] = "active", "", target.Revision
			return tx.Model(&stored).Updates(updates).Error
		}
		blocker, err := billingModeOutstandingPG(ctx, tx, userID)
		if err != nil {
			return err
		}
		if blocker == "" {
			held, err := r.redis.HLen(ctx, speedBillingHoldKeys(userID)[0]).Result()
			if err != nil {
				return fmt.Errorf("%w: speed_holds_unavailable", ErrBillingModeGateUnavailable)
			}
			if held > 0 {
				blocker = "untracked_speed_hold"
			}
		}
		if blocker != "" {
			updates["phase"], updates["blocker"] = "waiting", blocker
			if blocker == "untracked_speed_hold" || blocker == "legacy_task_review" || blocker == "funded_lane_obligations" || blocker == "orphan_task_owner" {
				updates["phase"] = "blocked"
			}
			return tx.Model(&stored).Updates(updates).Error
		}
		if stored.Generation >= common.MaxWalletQuota {
			return fmt.Errorf("%w: generation_exhausted", ErrBillingModeGateUnavailable)
		}
		stored.EffectiveMode, stored.Generation = target.TargetMode, stored.Generation+1
		stored.TargetMode, stored.TargetRevision, stored.AppliedRevision = target.TargetMode, target.Revision, target.Revision
		stored.Phase, stored.Blocker, stored.TransitionToken = "publishing", "publication_pending", token
		updates["effective_mode"], updates["generation"], updates["applied_revision"] = stored.EffectiveMode, stored.Generation, target.Revision
		updates["phase"], updates["blocker"], updates["transition_token"] = stored.Phase, stored.Blocker, token
		publish, resume = true, false
		return tx.Model(&stored).Updates(updates).Error
	})
	if err != nil {
		// Do not reopen on a transaction error: its COMMIT acknowledgement may
		// be unknown. A subsequent worker re-reads the durable generation.
		return err
	}
	if retained {
		return r.finishRetainedPublication(ctx, stored)
	}
	if publish {
		if token == "" {
			return fmt.Errorf("%w: transition_owner_missing", ErrBillingModeGateUnavailable)
		}
		if _, err := r.operate(ctx, stored, "publish", stored.EffectiveMode, stored.Generation, token); err != nil {
			return err
		}
		return r.db.WithContext(ctx).Model(&BillingModeAccount{}).
			Where("user_id = ? AND generation = ? AND transition_token = ? AND phase = ?", userID, stored.Generation, token, "publishing").
			Updates(map[string]any{"phase": "active", "blocker": "", "transition_token": "", "updated_at": time.Now().Unix()}).Error
	}
	if resume {
		_, err := r.operate(ctx, stored, "resume", stored.EffectiveMode, stored.Generation, token)
		return err
	}
	return nil
}

// This controller is enabled only on the qualified PostgreSQL deployment.
// Ordinary billing remains available on other supported databases with the
// optional gate disabled. Native JSON predicates keep this bounded to indexed
// account rows rather than loading a user's entire task history into memory.
func billingModeOutstandingPG(ctx context.Context, tx *gorm.DB, userID int) (string, error) {
	if tx == nil || tx.Dialector.Name() != "postgres" {
		return "database_not_qualified", nil
	}
	var count int64
	if err := tx.WithContext(ctx).Model(&BillingModeRetiredGeneration{}).Where("user_id = ? AND closed_at = 0", userID).Count(&count).Error; err != nil {
		return "", err
	}
	if count > 0 {
		return "retained_strict_responsibilities", nil
	}
	if err := tx.WithContext(ctx).Model(&BillingFinalization{}).Where("user_id = ? AND state NOT IN ?", userID,
		[]string{BillingSettled, BillingRefunded, BillingTaskOwned, BillingOperatorClosed}).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "strict_finalization_pending", nil
	}
	// A handoff is complete only when its destination still exists. Task-owned
	// rows survive terminal settlement, so treating every such row as busy would
	// permanently block accounts with successfully completed historical jobs.
	if err := tx.WithContext(ctx).Model(&BillingFinalization{}).
		Where("user_id = ? AND state = ?", userID, BillingTaskOwned).
		Where(`NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = billing_finalizations.task_id
		 AND t.user_id = billing_finalizations.user_id AND t.task_id = billing_finalizations.task_public_id)
		 AND NOT EXISTS (SELECT 1 FROM midjourneys m WHERE m.id = billing_finalizations.task_id
		 AND m.user_id = billing_finalizations.user_id AND m.billing_request_id = billing_finalizations.request_id)`).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "orphan_task_owner", nil
	}
	if err := tx.WithContext(ctx).Model(&Task{}).Where("user_id = ?", userID).
		Where(`status IS NULL OR status NOT IN ? OR settlement_pending = ?
		 OR COALESCE(private_data->>'financial_review_reason', '') <> ''
		 OR private_data->>'financial_intent' IS NOT NULL
		 OR private_data->>'pending_settlement' IS NOT NULL`, []TaskStatus{TaskStatusSuccess, TaskStatusFailure}, true).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "task_settlement_pending", nil
	}
	if err := tx.WithContext(ctx).Model(&Task{}).Where("user_id = ?", userID).
		Where(`COALESCE(private_data->>'financial_version', '') NOT IN ('2', '3')
		 OR COALESCE(private_data->>'submission_accounted', 'false') <> 'true'
		 OR COALESCE(private_data->>'financial_operation_id', '') = ''`).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "legacy_task_review", nil
	}
	if err := tx.WithContext(ctx).Model(&Task{}).Where("user_id = ? AND private_data->>'financial_version' = '3'", userID).
		Where(`NOT EXISTS (SELECT 1 FROM speed_billing_receipts s WHERE s.user_id = tasks.user_id
		 AND s.event_id = tasks.private_data->'speed_billing'->'event'->>'event_id')
		 OR NOT EXISTS (SELECT 1 FROM speed_billing_receipts s WHERE s.user_id = tasks.user_id
		 AND s.event_id = tasks.private_data->>'financial_operation_id')`).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "speed_task_receipt_pending", nil
	}
	if err := tx.WithContext(ctx).Model(&Midjourney{}).Where("user_id = ?", userID).
		Where("status IS NULL OR status NOT IN ? OR billing_accounted IS NOT TRUE OR (status = ? AND quota <> 0)", []string{"SUCCESS", "FAILURE"}, "FAILURE").Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "midjourney_settlement_pending", nil
	}
	if err := tx.WithContext(ctx).Model(&Midjourney{}).Where("user_id = ? AND speed_billing IS NOT NULL AND speed_billing <> '' AND speed_billing <> 'null'", userID).
		Where(`NOT EXISTS (SELECT 1 FROM speed_billing_receipts s WHERE s.user_id = midjourneys.user_id
		 AND s.event_id = midjourneys.speed_billing::jsonb->'event'->>'event_id')
		 OR (status = 'FAILURE' AND billing_original_quota > 0 AND NOT EXISTS
		 (SELECT 1 FROM speed_billing_receipts s WHERE s.user_id = midjourneys.user_id AND
		 s.event_id = 'speed:task:' || encode(sha256(convert_to((midjourneys.speed_billing::jsonb->'event'->>'event_id') || ':midjourney-refund', 'UTF8')), 'hex')))`).Count(&count).Error; err != nil {
		return "", err
	}
	if count != 0 {
		return "speed_midjourney_receipt_pending", nil
	}
	if tx.Migrator().HasTable("billing_lane_grants_v1") {
		if err := tx.WithContext(ctx).Table("billing_lane_grants_v1").Where("user_id = ? AND (phase <> ? OR held <> 0 OR open_requests <> 0 OR paid_available <> 0 OR key_available <> 0)", userID, "drained").Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return "funded_lane_obligations", nil
		}
	}
	return "", nil
}

func billingModeEventFingerprint(event SpeedBillingEvent) (string, error) {
	payload, err := common.Marshal(event)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

type billingModeEventScan struct {
	mu        sync.Mutex
	cursor    uint64
	remaining []string
}

func (r *billingModeGateRuntime) reconcileCommittedEvents(ctx context.Context, tx *gorm.DB, account BillingModeAccount) (string, error) {
	value, _ := r.eventScans.LoadOrStore(account.UserID, new(billingModeEventScan))
	scan := value.(*billingModeEventScan)
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if len(scan.remaining) == 0 {
		fields, next, err := r.redis.HScan(ctx, r.key(account.UserID), scan.cursor, "event:*", 64).Result()
		if err != nil {
			return "", fmt.Errorf("%w: pending_event_scan_unavailable", ErrBillingModeGateUnavailable)
		}
		scan.remaining, scan.cursor = fields, next
	}
	// COUNT is only a Redis hint (small hashes can be returned in one page).
	// Carry the unprocessed suffix in memory so each PG lookup remains bounded
	// and long-lived uncommitted events cannot starve later committed receipts.
	length := min(len(scan.remaining), 128)
	if length%2 != 0 {
		return "", fmt.Errorf("%w: pending_event_scan_invalid", ErrBillingModeGateUnavailable)
	}
	fields := scan.remaining[:length]
	scan.remaining = scan.remaining[length:]
	if len(fields) == 0 {
		return "", nil
	}
	fingerprints := make(map[string]string, len(fields)/2)
	ids := make([]string, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		id, ok := strings.CutPrefix(fields[i], "event:")
		if !ok || id == "" {
			return "", fmt.Errorf("%w: pending_event_scan_invalid", ErrBillingModeGateUnavailable)
		}
		ids, fingerprints[id] = append(ids, id), fields[i+1]
	}
	var receipts []SpeedBillingReceipt
	if err := tx.WithContext(ctx).Select("event_id", "user_id", "payload").
		Where("user_id = ? AND event_id IN ?", account.UserID, ids).Find(&receipts).Error; err != nil {
		return "", err
	}
	var blocker string
	for _, receipt := range receipts {
		digest := sha256.Sum256([]byte(receipt.Payload))
		if hex.EncodeToString(digest[:]) != fingerprints[receipt.EventID] {
			blocker = "speed_receipt_identity_mismatch"
			continue
		}
		var event SpeedBillingEvent
		if common.UnmarshalJsonStr(receipt.Payload, &event) != nil || event.UserID != account.UserID || event.EventID != receipt.EventID {
			blocker = "speed_receipt_identity_mismatch"
			continue
		}
		if event.Hold.Reserved && event.Hold.RequestID != "" {
			if err := SpeedBillingRelease(ctx, event.Hold); err != nil {
				return "", err
			}
		}
		if _, err := r.operate(ctx, account, "settled", event.EventID, fingerprints[event.EventID]); err != nil {
			return "", err
		}
	}
	return blocker, nil
}

// Registration precedes ALL queue/fallback paths. Enqueue failure leaves this
// member in place; only a confirmed PG receipt can remove it. Redis failure is
// fail-closed when the optional hot-switch protocol is installed.
func trackBillingModeSpeedEvent(ctx context.Context, event SpeedBillingEvent) error {
	r := activeBillingModeGate.Load()
	if r == nil {
		return nil
	}
	bounded, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	account, err := r.account(bounded, event.UserID)
	if err != nil {
		return err
	}
	fingerprint, err := billingModeEventFingerprint(event)
	if err != nil {
		return err
	}
	state, err := r.operate(bounded, account, "track", event.EventID, fingerprint)
	if err != nil {
		return err
	}
	if state.Code != 0 {
		return fmt.Errorf("%w: %s", ErrBillingModeGateUnavailable, state.Reason)
	}
	return nil
}

func releaseBillingModeCommittedEvents(userID int, events []SpeedBillingEvent) {
	r := activeBillingModeGate.Load()
	if r == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	account, err := r.account(ctx, userID)
	if err != nil {
		return
	}
	for _, event := range events {
		if event.Hold.Reserved && event.Hold.RequestID != "" {
			stillHeld, err := r.redis.HExists(ctx, speedBillingHoldKeys(userID)[0], event.Hold.RequestID).Result()
			if err != nil || stillHeld {
				// Retain the event until both its PG charge and its old temporary
				// hold release are known. A replay retries this same cleanup.
				continue
			}
		}
		fingerprint, err := billingModeEventFingerprint(event)
		if err != nil {
			return
		}
		if _, err := r.operate(ctx, account, "settled", event.EventID, fingerprint); err != nil {
			// The PG receipt is durable; retaining a responsibility is safe.
			// A later replay can release it without charging again.
			common.SysError("billing mode committed event release needs reconciliation")
			return
		}
	}
}
