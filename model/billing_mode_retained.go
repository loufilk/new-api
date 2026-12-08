package model

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"slices"
)

// A retained generation owns its original HTTP outcomes and all pre-handover
// strict financial obligations. Its Redis hash is never expired or recreated.
// ClosedAt is set only by an explicit audited reconciliation after old owners
// have finished; elapsed time and a target-mode change are not closure evidence.
type BillingModeRetiredGeneration struct {
	ClosureSnapshot    string `gorm:"type:text;not null;default:''"`
	ClosureProof       string `gorm:"type:varchar(64);not null;default:''"`
	UserID             int    `gorm:"primaryKey;autoIncrement:false"`
	Generation         int64  `gorm:"primaryKey;autoIncrement:false"`
	Mode               string `gorm:"type:varchar(16);not null"`
	NextGeneration     int64  `gorm:"type:bigint;not null"`
	TargetRevision     int64  `gorm:"type:bigint;not null"`
	GateNonce          string `gorm:"type:varchar(48);not null"`
	TransitionToken    string `gorm:"type:varchar(48);not null"`
	RequestsAtHandover int64
	UnknownAtHandover  int64
	CreatedAt          int64  `gorm:"autoCreateTime"`
	ClosedAt           int64  `gorm:"index"`
	ClosureCase        string `gorm:"type:varchar(64)"`
}

func (r *billingModeGateRuntime) finishRetainedPublication(ctx context.Context, account BillingModeAccount) error {
	var retired BillingModeRetiredGeneration
	if err := r.db.WithContext(ctx).Where("user_id = ? AND generation = ?", account.UserID, account.Generation-1).First(&retired).Error; err != nil {
		return err
	}
	if retired.Mode != common.BillingModeStrict || retired.NextGeneration != account.Generation ||
		retired.GateNonce != account.GateNonce || retired.TransitionToken != account.TransitionToken ||
		account.EffectiveMode != common.BillingModeSpeedFirst {
		return ErrBillingModeGateUnavailable
	}
	if _, err := r.operate(ctx, account, "publish_retained", account.EffectiveMode, account.Generation, account.TransitionToken); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Model(&BillingModeAccount{}).
		Where("user_id = ? AND generation = ? AND transition_token = ? AND phase = ?", account.UserID, account.Generation, account.TransitionToken, "publishing_retained").
		Updates(map[string]any{"phase": "active", "blocker": "", "transition_token": "", "active_requests": 0, "unknown_requests": 0, "pending_events": 0, "updated_at": common.GetTimestamp()}).Error
}

// EnableRetainedStrictHandover is an explicitly invoked maintenance operation.
// It requires every registered process to acknowledge capability 2 and the
// current revision. Operators must retire stopped older processes first.
// Subsequent ordinary UI changes preserve this installed protocol.
func EnableRetainedStrictHandover(ctx context.Context, expected int64, actorID int) (BillingModeControl, error) {
	var next BillingModeControl
	if DB == nil || ctx == nil || actorID <= 0 {
		return next, ErrBillingModeUnavailable
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := tx.First(&actor, actorID).Error; err != nil {
			return err
		}
		if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled {
			return ErrUserQuotaPermission
		}
		topic := SystemSyncTopic{Topic: SyncTopicBillingMode}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&topic).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("topic = ?", topic.Topic).First(&topic).Error; err != nil {
			return err
		}
		current, err := readBillingModeControl(tx)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return ErrBillingModeRevisionConflict
		}
		if current.TargetMode != common.BillingModeSpeedFirst || current.Revision >= common.MaxWalletQuota {
			return ErrBillingModeControlInvalid
		}
		next = current
		if current.RetainStrict {
			return nil
		}
		_, ready, err := billingModeNodes(tx, current)
		if err != nil {
			return err
		}
		if !ready {
			return ErrBillingModeClusterNotReady
		}
		next.RetainStrict = true
		next.Revision++
		next.UpdatedAt = common.GetTimestamp()
		next.UpdatedBy = actorID
		wire, err := common.Marshal(next)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).
			Create(&Option{Key: BillingModeControlOptionKey, Value: string(wire)}).Error; err != nil {
			return err
		}
		if err := bumpSyncTopic(tx, SyncTopicBillingMode); err != nil {
			return err
		}
		event := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("retained-strict:%d", next.Revision))))
		return tx.Create(&AuditLog{EventId: event, UserId: actorID, Username: actor.Username, ActorRole: actor.Role,
			CreatedAt: next.UpdatedAt, Category: AuditCategoryOperation, Action: "billing.retain_strict_handover", AuthMethod: "maintenance",
			Method: "CLI", Route: "billing-mode-maintenance", Status: 200, Success: true, RequestId: event, Content: string(wire)}).Error
	})
	return next, err
}

// Bulk enrollment uses the same nonce and Redis initializer as a real request;
// it never fabricates a customer request or replaces existing continuity data.
func EnrollBillingModeAccounts(ctx context.Context, after, limit int) (int, int, error) {
	r := activeBillingModeGate.Load()
	if r == nil {
		return after, 0, ErrBillingModeGateUnavailable
	}
	target, err := GetBillingModeControl(ctx)
	if err != nil {
		return after, 0, err
	}
	if !target.RetainStrict || target.TargetMode != common.BillingModeSpeedFirst {
		return after, 0, ErrBillingModeControlInvalid
	}
	var ids []int
	if err := r.db.WithContext(ctx).Model(&User{}).Where("id > ?", after).Order("id").Limit(min(max(limit, 1), 128)).Pluck("id", &ids).Error; err != nil {
		return after, 0, err
	}
	done := 0
	for _, id := range ids {
		if _, err := r.account(ctx, id); err != nil {
			return after, done, err
		}
		if err := r.advance(ctx, id, target, true); err != nil {
			return after, done, err
		}
		after = id
		done++
	}
	return after, done, nil
}

// CloseRetainedBillingGenerations records the full old gate before marking it
// closed. No request member is deleted. Redis atomically marks the archived
// snapshot closed and detaches it from current admission only after PG has
// durably recorded the case/proof. A retry finishes that exact decision.
func CloseRetainedBillingGenerations(ctx context.Context, plan BillingHistoricalClosurePlan, limit int) (int, error) {
	if err := plan.validate(); err != nil {
		return 0, err
	}
	r := activeBillingModeGate.Load()
	if r == nil {
		return 0, ErrBillingModeGateUnavailable
	}
	control, err := readBillingModeControl(r.db.WithContext(ctx))
	if err != nil {
		return 0, err
	}
	if control.Revision != plan.ControlRevision || !control.RetainStrict || control.TargetMode != common.BillingModeSpeedFirst {
		return 0, ErrBillingModeRevisionConflict
	}
	body, err := common.Marshal(plan)
	if err != nil {
		return 0, err
	}
	event := fmt.Sprintf("%x", sha256.Sum256([]byte("historical-closure:"+plan.CaseID)))
	var audit AuditLog
	if err := r.db.WithContext(ctx).First(&audit, "event_id = ?", event).Error; err != nil {
		return 0, err
	}
	if audit.Content != string(body) || audit.UserId != plan.OperatorID || !audit.Success || audit.ActorRole != common.RoleRootUser || audit.Action != "billing.historical_closure" {
		return 0, ErrLedgerIdempotencyConflict
	}
	var pending int64
	if err := r.db.WithContext(ctx).Model(&BillingFinalization{}).Where("created_at <= ? AND state NOT IN ?", plan.Cutoff,
		[]string{BillingSettled, BillingRefunded, BillingTaskOwned, BillingOperatorClosed}).Count(&pending).Error; err != nil {
		return 0, err
	}
	if pending != 0 {
		return 0, fmt.Errorf("historical financial owners remain: %d", pending)
	}
	var rows []BillingModeRetiredGeneration
	if err := r.db.WithContext(ctx).Where("closed_at = 0 AND created_at <= ?", plan.OldWritersStoppedAt).Order("user_id,generation").Limit(min(max(limit, 1), 128)).Find(&rows).Error; err != nil {
		return 0, err
	}
	done := 0
	for _, retired := range rows {
		archive := fmt.Sprintf("%s:generation:%d", r.key(retired.UserID), retired.Generation)
		if retired.ClosureCase == "" {
			snapshot, err := r.redis.HGetAll(ctx, archive).Result()
			if err != nil {
				return done, err
			}
			if snapshot["_nonce"] != retired.GateNonce || snapshot["_run"] != r.runID || snapshot["_generation"] != fmt.Sprint(retired.Generation) ||
				snapshot["_mode"] != "strict" || snapshot["_pending"] != "0" || snapshot["_closed"] != "" {
				return done, ErrBillingModeGateUnavailable
			}
			pairs := make([]string, 0, len(snapshot)*2)
			keys := make([]string, 0, len(snapshot))
			for key := range snapshot {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				pairs = append(pairs, key, snapshot[key])
			}
			wire, err := common.Marshal(pairs)
			if err != nil {
				return done, err
			}
			record := r.db.WithContext(ctx).Model(&BillingModeRetiredGeneration{}).
				Where("user_id = ? AND generation = ? AND closure_case = '' AND closed_at = 0", retired.UserID, retired.Generation).
				Updates(map[string]any{"closure_case": plan.CaseID, "closure_snapshot": string(wire), "closure_proof": plan.QuiescenceProofSHA256})
			if record.Error != nil {
				return done, record.Error
			}
			if err := r.db.WithContext(ctx).First(&retired, "user_id = ? AND generation = ?", retired.UserID, retired.Generation).Error; err != nil {
				return done, err
			}
		}
		if retired.ClosureCase != plan.CaseID || retired.ClosureProof != plan.QuiescenceProofSHA256 {
			return done, ErrLedgerIdempotencyConflict
		}
		var pairs []string
		if err := common.UnmarshalJsonStr(retired.ClosureSnapshot, &pairs); err != nil || len(pairs) < 18 || len(pairs)%2 != 0 {
			return done, ErrBillingModeGateUnavailable
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(plan.CaseID+":"+retired.ClosureProof+":"+retired.ClosureSnapshot)))
		args := []any{r.runID, retired.GateNonce, retired.Generation, digest}
		for _, pair := range pairs {
			args = append(args, pair)
		}
		if err := billingModeCloseRetainedScript.Run(ctx, r.redis, []string{r.key(retired.UserID), archive}, args...).Err(); err != nil {
			return done, err
		}
		if err := r.db.WithContext(ctx).Model(&BillingModeRetiredGeneration{}).
			Where("user_id = ? AND generation = ? AND closure_case = ? AND closure_proof = ? AND closed_at = 0", retired.UserID, retired.Generation, plan.CaseID, plan.QuiescenceProofSHA256).
			Update("closed_at", common.GetTimestamp()).Error; err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

var billingModeCloseRetainedScript = redis.NewScript(
	"local run=string.match(redis.call('INFO','server'),'run_id:([^\\r\\n]+)')\n" +
		"if run~=ARGV[1] then return redis.error_reply('redis_continuity_lost') end\n" +
		"for _,key in ipairs(KEYS) do if redis.call('PTTL',key)~=-1 or redis.call('HGET',key,'_nonce')~=ARGV[2] or redis.call('HGET',key,'_run')~=run then return redis.error_reply('gate_identity_changed') end end\n" +
		"if redis.call('HGET',KEYS[2],'_generation')~=ARGV[3] then return redis.error_reply('retained_generation_changed') end\n" +
		"if redis.call('HGET',KEYS[2],'_closed')==ARGV[4] then return 0 end\n" +
		"if redis.call('HGET',KEYS[1],'_retained')~=ARGV[3] or redis.call('HLEN',KEYS[2])~=(#ARGV-4)/2 then return redis.error_reply('retained_snapshot_changed') end\n" +
		"for i=5,#ARGV,2 do if redis.call('HGET',KEYS[2],ARGV[i])~=ARGV[i+1] then return redis.error_reply('retained_snapshot_changed') end end\n" +
		"redis.call('HSET',KEYS[2],'_closed',ARGV[4]);redis.call('HSET',KEYS[1],'_retained','0');return 0")
