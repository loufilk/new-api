package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
	"testing"
	"time"
)

func retainedTarget(t *testing.T) BillingModeControl {
	t.Helper()
	target := setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	target.RetainStrict = true
	wire, err := common.Marshal(target)
	require.NoError(t, err)
	require.NoError(t, DB.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Option{Key: BillingModeControlOptionKey, Value: string(wire)}).Error)
	billingModeControl.Store(&target)
	return target
}
func TestBillingModeRetainedLiveAndUnknownOwners(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	live, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-live")
	require.NoError(t, err)
	unknown, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-unknown")
	require.NoError(t, err)
	require.NoError(t, unknown.MarkUnknown(t.Context(), ""))
	pending := BillingFinalization{RequestID: "retained-old-pg", UserID: f.user.Id, Source: "wallet", State: BillingSettlementReview, ActualQuota: 9}
	require.NoError(t, DB.Create(&pending).Error)
	target := retainedTarget(t)
	require.NoError(t, r.advance(t.Context(), f.user.Id, target, true))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-new-speed")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, next.Snapshot().Mode)
	assert.Equal(t, live.Snapshot().Generation+1, next.Snapshot().Generation)
	assert.Equal(t, common.BillingModeStrict, live.Snapshot().Mode)
	require.NoError(t, live.Release(t.Context()))
	require.ErrorIs(t, unknown.Release(t.Context()), ErrBillingModeRequestUnknown)
	oldKey := fmt.Sprintf("%s:generation:%d", r.key(f.user.Id), live.Snapshot().Generation)
	assert.Equal(t, "1", common.RDB.HGet(t.Context(), oldKey, "_requests").Val())
	assert.Equal(t, "1", common.RDB.HGet(t.Context(), oldKey, "_unknown").Val())
	require.NoError(t, next.Release(t.Context()))
	require.NoError(t, DB.First(&pending, "request_id = ?", pending.RequestID).Error)
	assert.Equal(t, BillingSettlementReview, pending.State)
	assert.Equal(t, 9, pending.ActualQuota)
	// Targeting strict again cannot forget the retained generation.
	reverse := setBillingModeTestTarget(t, common.BillingModeStrict, 2)
	require.NoError(t, r.advance(t.Context(), f.user.Id, reverse, true))
	var a BillingModeAccount
	require.NoError(t, DB.First(&a, f.user.Id).Error)
	assert.Equal(t, "retained_strict_responsibilities", a.Blocker)
}
func TestBillingModeRetainedPublicationRecoveryAndMissingArchive(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	old, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-publish-old")
	require.NoError(t, err)
	target := retainedTarget(t)
	hook := &billingModePublishFailure{action: "publish_retained"}
	hook.fail.Store(true)
	r.redis.AddHook(hook)
	require.Error(t, r.advance(t.Context(), f.user.Id, target, true))
	var a BillingModeAccount
	require.NoError(t, DB.First(&a, f.user.Id).Error)
	assert.Equal(t, "publishing_retained", a.Phase)
	blocked, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, err = AcquireBillingModeRequest(blocked, f.user.Id, "retained-publish-blocked")
	cancel()
	require.Error(t, err)
	hook.fail.Store(false)
	require.NoError(t, r.advance(t.Context(), f.user.Id, target, false), "recover committed publication even while cluster is temporarily unready")
	require.NoError(t, ConfigureBillingModeGate(t.Context(), true))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-after-restart")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, next.Snapshot().Mode)
	require.NoError(t, old.MarkUnknown(t.Context(), "late-old-outcome"))
	oldKey := fmt.Sprintf("%s:generation:%d", r.key(f.user.Id), old.Snapshot().Generation)
	assert.Equal(t, "1", common.RDB.HGet(t.Context(), oldKey, "_unknown").Val())
	require.NoError(t, next.Release(t.Context()))
	require.NoError(t, common.RDB.Del(t.Context(), oldKey).Err())
	_, err = AcquireBillingModeRequest(t.Context(), f.user.Id, "missing-retained-archive")
	require.ErrorContains(t, err, "retained_generation_missing_or_corrupt")
}
func TestBillingModeRetainedNewAccountStartsSpeed(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	require.NoError(t, DB.Create(&BillingFinalization{RequestID: "retained-unenrolled-history", UserID: f.user.Id, Source: "wallet", State: BillingHeld}).Error)
	retainedTarget(t)
	request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-first-ever-request")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, request.Snapshot().Mode)
	assert.EqualValues(t, 2, request.Snapshot().Generation)
	require.NoError(t, request.Release(t.Context()))
	var n int64
	require.NoError(t, DB.Model(&BillingModeRetiredGeneration{}).Where("user_id = ?", f.user.Id).Count(&n).Error)
	assert.EqualValues(t, 1, n)
	// Repeated enrollment cannot create another generation.
	require.NoError(t, r.advance(t.Context(), f.user.Id, BillingModeControlSnapshot(), true))
	require.NoError(t, DB.Model(&BillingModeRetiredGeneration{}).Where("user_id = ?", f.user.Id).Count(&n).Error)
	assert.EqualValues(t, 1, n)
}
func TestBillingModeRetainedActivationRequiresCapableCluster(t *testing.T) {
	f, _ := billingModeAccountFixture(t)
	require.NoError(t, DB.AutoMigrate(&AuditLog{}))
	require.NoError(t, DB.Where("action = ?", "billing.retain_strict_handover").Delete(&AuditLog{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("action = ?", "billing.retain_strict_handover").Delete(&AuditLog{}).Error)
	})
	require.NoError(t, DB.Model(&User{}).Where("id = ?", f.user.Id).Update("role", common.RoleRootUser).Error)
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	oldAck := BillingModeNodeAcknowledgment{Capability: 1, RuntimeReady: true, ProcessRole: "combined", GatewayIngress: true, SettlementWorker: true, TargetMode: common.BillingModeSpeedFirst, ControlRevision: 1}
	info := map[string]any{"sync": map[string]any{SyncTopicBillingMode: map[string]any{"applied_at": common.GetTimestamp(), "billing_mode": oldAck}}}
	require.NoError(t, UpsertSystemInstance("retained-old-node", info, common.GetTimestamp(), common.GetTimestamp()))
	t.Cleanup(func() {
		require.NoError(t, DB.Where("node_name = ?", "retained-old-node").Delete(&SystemInstance{}).Error)
	})
	_, err := EnableRetainedStrictHandover(t.Context(), 1, f.user.Id)
	require.ErrorIs(t, err, ErrBillingModeClusterNotReady)
	require.NoError(t, DB.Where("node_name = ?", "retained-old-node").Delete(&SystemInstance{}).Error)
	next, err := EnableRetainedStrictHandover(t.Context(), 1, f.user.Id)
	require.NoError(t, err)
	assert.True(t, next.RetainStrict)
	assert.EqualValues(t, 2, next.Revision)
	again, err := EnableRetainedStrictHandover(t.Context(), 2, f.user.Id)
	require.NoError(t, err)
	assert.Equal(t, next, again)
}

func TestBillingModeRetainedClosurePreservesAuditAndAllowsReverse(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	require.NoError(t, DB.AutoMigrate(&AuditLog{}))
	old, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-close-unknown")
	require.NoError(t, err)
	require.NoError(t, old.MarkUnknown(t.Context(), ""))
	target := retainedTarget(t)
	require.NoError(t, r.advance(t.Context(), f.user.Id, target, true))
	plan := BillingHistoricalClosurePlan{ControlRevision: target.Revision, CaseID: "gate-closure-qa", OperatorID: f.user.Id, Cutoff: common.GetTimestamp(), OldWritersStoppedAt: common.GetTimestamp(),
		QuiescenceProofSHA256: strings.Repeat("a", 64), FixedManualCaseID: "fixture", Policy: "frozen_review_difference_capped_paid_else_no_additional"}
	body, err := common.Marshal(plan)
	require.NoError(t, err)
	event := fmt.Sprintf("%x", sha256.Sum256([]byte("historical-closure:"+plan.CaseID)))
	require.NoError(t, DB.Where("event_id = ?", event).Delete(&AuditLog{}).Error)
	t.Cleanup(func() { require.NoError(t, DB.Where("event_id = ?", event).Delete(&AuditLog{}).Error) })
	require.NoError(t, DB.Create(&AuditLog{EventId: event, UserId: f.user.Id, ActorRole: common.RoleRootUser, Action: "billing.historical_closure", Success: true, Content: string(body)}).Error)
	n, err := CloseRetainedBillingGenerations(t.Context(), plan, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = CloseRetainedBillingGenerations(t.Context(), plan, 10)
	require.NoError(t, err)
	assert.Zero(t, n)
	archive := fmt.Sprintf("%s:generation:%d", r.key(f.user.Id), old.Snapshot().Generation)
	assert.Equal(t, "unknown:"+old.owner, common.RDB.HGet(t.Context(), archive, "request:"+old.request).Val(), "audit member is preserved")
	assert.NotEmpty(t, common.RDB.HGet(t.Context(), archive, "_closed").Val())
	assert.Equal(t, "0", common.RDB.HGet(t.Context(), r.key(f.user.Id), "_retained").Val())
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-closed-new")
	require.NoError(t, err)
	require.NoError(t, next.Release(t.Context()))
	reverse := setBillingModeTestTarget(t, common.BillingModeStrict, 2)
	require.NoError(t, r.advance(t.Context(), f.user.Id, reverse, true))
	final, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-closed-reverse")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeStrict, final.Snapshot().Mode)
	require.NoError(t, final.Release(t.Context()))
}

func TestBillingModeRetainedOldAndNewChargesKeepIndependentReceipts(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	old, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-financial-old")
	require.NoError(t, err)
	receipt := BillingFinalization{RequestID: "retained-financial-owner", UserID: f.user.Id, Source: "wallet", State: BillingSettlementReview, SourceHeld: 20, PreConsumed: 20, Paid: 20, ActualQuota: 25}
	_, err = DebitQuota(LedgerEntry{UserId: f.user.Id, Delta: 20, Reason: LedgerReasonBillingPreConsume, ReferenceType: "relay", ReferenceId: receipt.RequestID, RequestId: receipt.RequestID, IdempotencyKey: "billing:preconsume:" + receipt.RequestID})
	require.NoError(t, err)
	require.NoError(t, DB.Create(&receipt).Error)
	target := retainedTarget(t)
	require.NoError(t, r.advance(t.Context(), f.user.Id, target, true))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "retained-financial-new")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeStrict, old.Snapshot().Mode)
	assert.Equal(t, common.BillingModeSpeedFirst, next.Snapshot().Mode)
	speedEvent := f.event("retained-financial-speed", 30)
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{speedEvent})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Applied)
	settle := func(tx *gorm.DB) error {
		_, err := DebitQuotaTx(tx, LedgerEntry{UserId: f.user.Id, Delta: 5, Reason: LedgerReasonBillingSettle,
			ReferenceType: "relay", ReferenceId: receipt.RequestID, RequestId: receipt.RequestID, IdempotencyKey: "billing:settle:" + receipt.RequestID})
		return err
	}
	applied, err := SettleBillingFinalization(t.Context(), receipt, 25, settle)
	require.NoError(t, err)
	assert.True(t, applied)
	applied, err = SettleBillingFinalization(t.Context(), receipt, 25, settle)
	require.NoError(t, err)
	assert.False(t, applied)
	result, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{speedEvent})
	require.NoError(t, err)
	assert.Zero(t, result.Applied)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 945, user.Quota)
	require.NoError(t, old.Release(t.Context()))
	require.NoError(t, next.Release(t.Context()))
	var owner BillingFinalization
	require.NoError(t, DB.First(&owner, "request_id = ?", receipt.RequestID).Error)
	assert.Equal(t, BillingSettled, owner.State)
	assert.Equal(t, 25, owner.ActualQuota)
}
