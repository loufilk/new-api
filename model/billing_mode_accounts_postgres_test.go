package model

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func billingModeAccountFixture(t *testing.T) (speedBillingFixture, *billingModeGateRuntime) {
	t.Helper()
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}, &Midjourney{}, &SystemInstance{}))
	require.NoError(t, MigrateBillingModeAccounts(DB))
	oldRuntime, oldControl := activeBillingModeGate.Load(), billingModeControl.Load()
	var oldOption Option
	oldOptionResult := DB.Where(&Option{Key: BillingModeControlOptionKey}).Limit(1).Find(&oldOption)
	require.NoError(t, oldOptionResult.Error)
	require.NoError(t, DB.Where(&Option{Key: BillingModeControlOptionKey}).Delete(&Option{}).Error)
	activeBillingModeGate.Store(nil)
	billingModeControl.Store(nil)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled, cfg.HotSwitchEnabled = false, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, ConfigureBillingModeGate(t.Context(), true))
	r := activeBillingModeGate.Load()
	require.NotNil(t, r)
	t.Cleanup(func() {
		keys, err := common.RDB.Keys(context.Background(), r.key(f.user.Id)+":generation:*").Result()
		require.NoError(t, err)
		if len(keys) > 0 {
			require.NoError(t, common.RDB.Del(context.Background(), keys...).Err())
		}
		require.NoError(t, common.RDB.Del(context.Background(), r.key(f.user.Id)).Err())
		for _, value := range []any{&BillingModeAccount{}, &BillingModeRetiredGeneration{}, &BillingFinalization{}, &Task{}, &Midjourney{}} {
			require.NoError(t, DB.Where("user_id = ?", f.user.Id).Delete(value).Error)
		}
		require.NoError(t, DB.Where("id = ?", 1).Delete(&BillingModeRedisFence{}).Error)
		require.NoError(t, DB.Where("node_name = ?", "billing-mode-account-fixture").Delete(&SystemInstance{}).Error)
		require.NoError(t, DB.Where(&Option{Key: BillingModeControlOptionKey}).Delete(&Option{}).Error)
		if oldOptionResult.RowsAffected != 0 {
			require.NoError(t, DB.Create(&oldOption).Error)
		}
		activeBillingModeGate.Store(oldRuntime)
		billingModeControl.Store(oldControl)
	})
	return f, r
}

func setBillingModeTestTarget(t *testing.T, mode string, revision int64) BillingModeControl {
	t.Helper()
	control := BillingModeControl{TargetMode: mode, Revision: revision, UpdatedBy: 1, UpdatedAt: time.Now().Unix()}
	payload, err := common.Marshal(control)
	require.NoError(t, err)
	require.NoError(t, DB.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Option{Key: BillingModeControlOptionKey, Value: string(payload)}).Error)
	billingModeControl.Store(&control)
	ack := BillingModeNodeAcknowledgment{Capability: BillingModeCapability, RuntimeReady: true, ProcessRole: "combined",
		GatewayIngress: true, SettlementWorker: true, TargetMode: mode, ControlRevision: revision}
	info := map[string]any{"sync": map[string]any{SyncTopicBillingMode: map[string]any{"applied_at": common.GetTimestamp(), "billing_mode": ack}}}
	require.NoError(t, UpsertSystemInstance("billing-mode-account-fixture", info, common.GetTimestamp(), common.GetTimestamp()))
	return control
}

func TestBillingModeAccountPostgresBusyRequestsAndStrictRecoveryKeepOriginalMode(t *testing.T) {
	f, _ := billingModeAccountFixture(t)
	first, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-first")
	require.NoError(t, err)
	require.Equal(t, common.BillingModeStrict, first.Snapshot().Mode)
	target := setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	beforeScan, err := BillingModeGateStatusForControl(t.Context(), target)
	require.NoError(t, err)
	require.Len(t, beforeScan.Accounts, 1)
	assert.Equal(t, common.BillingModeSpeedFirst, beforeScan.Accounts[0].TargetMode)
	assert.Equal(t, "waiting_for_controller", beforeScan.Accounts[0].Blocker)
	assert.EqualValues(t, 1, beforeScan.Reasons["waiting_for_controller"])
	oldSnapshot, err := BillingModeGateStatusForControl(t.Context(), BillingModeControl{TargetMode: common.BillingModeStrict})
	require.NoError(t, err)
	assert.True(t, oldSnapshot.Ready, "one response uses its captured target instead of re-reading another revision")
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	second, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-second")
	require.NoError(t, err)
	assert.Equal(t, first.Snapshot(), second.Snapshot(), "a busy account keeps serving in its original generation")
	require.NoError(t, first.Release(t.Context()))
	require.NoError(t, second.Release(t.Context()))
	owner := BillingFinalization{RequestID: "mode-pending-refund", UserID: f.user.Id, Source: "wallet", State: BillingRefundReady}
	require.NoError(t, DB.Create(&owner).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err := BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Strict)
	assert.EqualValues(t, 1, summary.Reasons["strict_finalization_pending"])
	assert.False(t, summary.Ready)
	third, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-third")
	require.NoError(t, err)
	assert.Equal(t, first.Snapshot(), third.Snapshot(), "PG recovery must not shut the account's old admission path")
	require.NoError(t, third.Release(t.Context()))
	require.NoError(t, DB.Model(&owner).Update("state", BillingRefunded).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	fourth, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-fourth")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, fourth.Snapshot().Mode)
	assert.Equal(t, first.Snapshot().Generation+1, fourth.Snapshot().Generation)
	assert.Equal(t, common.BillingModeStrict, first.Snapshot().Mode, "completed owners never change their mode")
	require.NoError(t, fourth.Release(t.Context()))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.True(t, summary.Ready)
	assert.EqualValues(t, 1, summary.SpeedFirst)
	require.ErrorContains(t, ConfigureBillingModeGate(t.Context(), false), "installed_gate_cannot_be_bypassed")
}

func TestBillingModeAccountPostgresSpeedQueueResponsibilitySurvivesHTTPRelease(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	initial, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-initial")
	require.NoError(t, err)
	require.NoError(t, initial.Release(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-async")
	require.NoError(t, err)
	stop, err := StartSpeedBilling(context.Background(), false)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stop(context.Background())) })
	event := f.event("mode-async-charge", 30)
	require.NoError(t, EnqueueSpeedBilling(t.Context(), event))
	require.NoError(t, request.Release(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeStrict, 2)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err := BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["speed_settlement_pending"])
	var before User
	require.NoError(t, DB.First(&before, f.user.Id).Error)
	assert.Equal(t, 1000, before.Quota, "queue acceptance is not a PostgreSQL charge")
	cleanupOutage := &billingModePublishFailure{action: "settled"}
	cleanupOutage.fail.Store(true)
	r.redis.AddHook(cleanupOutage)
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Applied)
	account, err := r.account(t.Context(), f.user.Id)
	require.NoError(t, err)
	state, err := r.operate(t.Context(), account, "peek")
	require.NoError(t, err)
	assert.EqualValues(t, 1, state.Pending, "a lost cleanup reply keeps the responsibility after PG commits")
	messages, err := common.RDB.XRange(t.Context(), common.SpeedBillingConfigSnapshot().Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, messages, 1)
	// The queue worker ACKs a successful PG transaction even if Redis hold
	// cleanup was unavailable. Reconciliation must not require its delivery.
	require.NoError(t, common.RDB.XDel(t.Context(), common.SpeedBillingConfigSnapshot().Stream, messages[0].ID).Err())
	cleanupOutage.fail.Store(false)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-after-queue")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeStrict, next.Snapshot().Mode)
	require.NoError(t, next.Release(t.Context()))
	result, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Duplicates)
	var after User
	require.NoError(t, DB.First(&after, f.user.Id).Error)
	assert.Equal(t, 970, after.Quota, "old-mode replay after handoff does not charge again")
	state, err = r.operate(t.Context(), account, "peek")
	require.NoError(t, err)
	assert.Zero(t, state.Pending)
}

func TestBillingModeAccountPostgresUnknownAndMissingRedisNeverBecomeEmpty(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-unknown")
	require.NoError(t, err)
	client := r.redis
	unavailable := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 20 * time.Millisecond})
	t.Cleanup(func() { require.NoError(t, unavailable.Close()) })
	r.redis = unavailable
	require.Error(t, request.MarkUnknown(t.Context(), "upstream_delivery_unknown"))
	r.redis = client
	require.ErrorIs(t, request.Release(t.Context()), ErrBillingModeRequestUnknown, "unknown remains sticky even when its Redis annotation failed")
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	var account BillingModeAccount
	require.NoError(t, DB.First(&account, f.user.Id).Error)
	assert.Equal(t, common.BillingModeStrict, account.EffectiveMode)
	assert.EqualValues(t, 1, account.ActiveRequests)
	ttl, err := client.PTTL(t.Context(), r.key(f.user.Id)).Result()
	require.NoError(t, err)
	assert.Negative(t, ttl, "responsibility storage has no automatic expiry")
	require.NoError(t, client.Del(t.Context(), r.key(f.user.Id)).Err())
	_, err = AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-after-data-loss")
	require.ErrorContains(t, err, "gate_state_missing")
	assert.Zero(t, client.Exists(t.Context(), r.key(f.user.Id)).Val(), "PG enrollment prevents recreating a lost hash as empty")
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	require.NoError(t, DB.First(&account, f.user.Id).Error)
	assert.Equal(t, "blocked", account.Phase)
	assert.Equal(t, "gate_state_missing", account.Blocker)
	assert.Equal(t, common.BillingModeStrict, account.EffectiveMode)
}

func TestBillingModeAccountPostgresWarmAdmissionChecksRedisProcessIdentity(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-process-before")
	require.NoError(t, err)
	require.NoError(t, request.Release(t.Context()))
	original := r.runID
	r.runID = strings.Repeat("0", 40)
	// Both persisted expectations and restored hash metadata may agree with an
	// OLD process. The live INFO check inside registration must still reject it.
	require.NoError(t, r.redis.HSet(t.Context(), r.key(f.user.Id), "_run", r.runID).Err())
	_, err = AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-process-after")
	require.ErrorContains(t, err, "redis_continuity_lost")
	r.runID = original
	require.NoError(t, r.redis.HSet(t.Context(), r.key(f.user.Id), "_run", original).Err())
	require.NoError(t, DB.Model(&BillingModeRedisFence{}).Where("id = ?", 1).Update("run_id", strings.Repeat("0", 40)).Error)
	require.ErrorContains(t, ConfigureBillingModeGate(t.Context(), true), "redis_continuity_lost_reconciliation_required")
}

type billingModePublishFailure struct {
	fail   atomic.Bool
	action string
}

func (h *billingModePublishFailure) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *billingModePublishFailure) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *billingModePublishFailure) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		args := cmd.Args()
		action := h.action
		if action == "" {
			action = "publish"
		}
		actionIndex := 0
		if len(args) > 2 {
			if n, ok := args[2].(int); ok {
				actionIndex = 3 + n
			}
		}
		if actionIndex > 0 && len(args) > actionIndex && (cmd.Name() == "evalsha" || cmd.Name() == "eval") && args[actionIndex] == action && h.fail.Load() {
			return errors.New("injected Redis publication outage")
		}
		return next(ctx, cmd)
	}
}

func TestBillingModeAccountPostgresInterruptedPublicationAndStaleWorker(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	initial, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-publication-initial")
	require.NoError(t, err)
	require.NoError(t, initial.Release(t.Context()))
	target := setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	hook := new(billingModePublishFailure)
	hook.fail.Store(true)
	r.redis.AddHook(hook)
	require.Error(t, AdvanceBillingModeAccounts(t.Context(), 16))
	var committed BillingModeAccount
	require.NoError(t, DB.First(&committed, f.user.Id).Error)
	assert.Equal(t, "publishing", committed.Phase)
	assert.Equal(t, common.BillingModeSpeedFirst, committed.EffectiveMode)
	blocked, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, err = AcquireBillingModeRequest(blocked, f.user.Id, "mode-publication-blocked")
	cancel()
	require.Error(t, err, "new requests cannot read the old Redis generation after PG commits the next one")
	hook.fail.Store(false)
	require.NoError(t, DB.Model(&SystemInstance{}).Where("node_name = ?", "billing-mode-account-fixture").Update("last_seen_at", common.GetTimestamp()-1000).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	current, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-publication-recovered")
	require.NoError(t, err)
	assert.Equal(t, target.TargetMode, current.Snapshot().Mode)
	assert.Equal(t, committed.Generation, current.Snapshot().Generation, "recovery publishes the committed generation without another increment")
	require.NoError(t, current.Release(t.Context()))
	// The authoritative control read wins over a delayed node's local snapshot.
	billingModeControl.Store(&BillingModeControl{TargetMode: common.BillingModeStrict})
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	require.NoError(t, r.advance(t.Context(), f.user.Id, BillingModeControl{TargetMode: common.BillingModeStrict}, true))
	var unchanged BillingModeAccount
	require.NoError(t, DB.First(&unchanged, f.user.Id).Error)
	assert.Equal(t, committed.Generation, unchanged.Generation)
	assert.Equal(t, common.BillingModeSpeedFirst, unchanged.EffectiveMode)
}

func TestBillingModeAccountPostgresTaskAndMidjourneyObligationsBlockSwitch(t *testing.T) {
	f, _ := billingModeAccountFixture(t)
	request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-task-initial")
	require.NoError(t, err)
	require.NoError(t, request.Release(t.Context()))
	task := Task{TaskID: "mode-live-task", UserId: f.user.Id, Status: TaskStatusInProgress,
		PrivateData: TaskPrivateData{FinancialVersion: 2, SubmissionAccounted: true}}
	require.NoError(t, DB.Create(&task).Error)
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err := BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["task_settlement_pending"])
	task.Status = TaskStatusSuccess
	require.NoError(t, DB.Model(&task).Update("status", task.Status).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["legacy_task_review"], "a provider terminal state alone is not a financial terminal receipt")
	task.PrivateData.FinancialOperationID = "mode-task-final"
	require.NoError(t, DB.Model(&task).Select("private_data").Updates(&task).Error)
	mj := Midjourney{UserId: f.user.Id, MjId: "mode-mj", Status: "FAILURE", Quota: 10, BillingAccounted: true}
	require.NoError(t, DB.Create(&mj).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["midjourney_settlement_pending"])
	require.NoError(t, DB.Model(&mj).Update("quota", 0).Error)
	original := f.event("mode-terminal-speed-task", 20)
	correction := original
	correction.EventID, correction.Quota, correction.Adjustment = "mode-terminal-speed-correction", -5, true
	terminal := Task{TaskID: "mode-terminal-speed-task", UserId: f.user.Id, Status: TaskStatusSuccess, Quota: 15,
		PrivateData: TaskPrivateData{FinancialVersion: 3, SubmissionAccounted: true, FinancialOperationID: correction.EventID,
			SpeedBilling: &SpeedTaskBillingSnapshot{Mode: SpeedTaskBillingMode, Event: original}}}
	require.NoError(t, DB.Create(&terminal).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["speed_task_receipt_pending"], "the task's accepted enqueue marker is not a PG receipt")
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{original})
	require.NoError(t, err)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["speed_task_receipt_pending"], "both original and correction must be committed")
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{correction})
	require.NoError(t, err)
	mjOriginal := f.event("mode-terminal-speed-mj", 30)
	mj.SpeedBilling = &SpeedTaskBillingSnapshot{Mode: SpeedTaskBillingMode, Event: mjOriginal}
	mj.BillingOriginalQuota, mj.BillingRequestID = 30, mjOriginal.RequestID
	require.NoError(t, DB.Model(&mj).Select("speed_billing", "billing_original_quota", "billing_request_id").Updates(&mj).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	summary, err = BillingModeGateStatus(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary.Reasons["speed_midjourney_receipt_pending"])
	mjRefund := mjOriginal
	mjRefund.EventID, mjRefund.Quota, mjRefund.Adjustment = "speed:task:"+BillingTokenFingerprint(mjOriginal.EventID+":midjourney-refund"), -30, true
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{mjOriginal, mjRefund})
	require.NoError(t, err)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-task-after")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, next.Snapshot().Mode)
	require.NoError(t, next.Release(t.Context()))
}

type billingModeConcurrencyBarrier struct {
	prepared       chan struct{}
	continueSwitch chan struct{}
	waiting        chan struct{}
	preparedOnce   sync.Once
	waitingOnce    sync.Once
}

func (h *billingModeConcurrencyBarrier) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *billingModeConcurrencyBarrier) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *billingModeConcurrencyBarrier) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		args := cmd.Args()
		if err != nil || len(args) <= 5 || cmd.Name() != "evalsha" && cmd.Name() != "eval" {
			return err
		}
		value, ok := cmd.(*redis.Cmd)
		if !ok {
			return err
		}
		result, resultErr := value.Slice()
		if resultErr != nil || len(result) == 0 {
			return err
		}
		if args[5] == "prepare" && result[0] == int64(0) && h.prepared != nil {
			h.preparedOnce.Do(func() { close(h.prepared) })
			select {
			case <-h.continueSwitch:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if args[5] == "register" && result[0] == int64(1) && h.waiting != nil {
			h.waitingOnce.Do(func() { close(h.waiting) })
		}
		return err
	}
}

func TestBillingModeAccountPostgresConcurrentGatewaysAndControllers(t *testing.T) {
	f, firstNode := billingModeAccountFixture(t)
	secondClient := redis.NewClient(common.RDB.Options())
	t.Cleanup(func() { require.NoError(t, secondClient.Close()) })
	secondNode := &billingModeGateRuntime{db: DB, redis: secondClient, runID: firstNode.runID, namespace: firstNode.namespace}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	first, err := firstNode.acquire(ctx, f.user.Id, "mode-node-one")
	require.NoError(t, err)
	second, err := secondNode.acquire(ctx, f.user.Id, "mode-node-two")
	require.NoError(t, err)
	target := setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	controllerResults := make(chan error, 2)
	var controllers sync.WaitGroup
	for _, node := range []*billingModeGateRuntime{firstNode, secondNode} {
		controllers.Go(func() { controllerResults <- node.advance(ctx, f.user.Id, target, true) })
	}
	controllers.Wait()
	require.NoError(t, <-controllerResults)
	require.NoError(t, <-controllerResults)
	stillStrict, err := secondNode.acquire(ctx, f.user.Id, "mode-third-old")
	require.NoError(t, err)
	assert.Equal(t, first.Snapshot(), stillStrict.Snapshot())
	require.NoError(t, stillStrict.Release(ctx))
	require.NoError(t, first.Release(ctx))
	require.NoError(t, firstNode.advance(ctx, f.user.Id, target, true))
	var before BillingModeAccount
	require.NoError(t, DB.First(&before, f.user.Id).Error)
	assert.Equal(t, common.BillingModeStrict, before.EffectiveMode, "one other gateway's old lease prevents cutover")
	require.NoError(t, second.Release(ctx))
	barrier := &billingModeConcurrencyBarrier{prepared: make(chan struct{}), continueSwitch: make(chan struct{}), waiting: make(chan struct{})}
	firstNode.redis.AddHook(barrier)
	secondNode.redis.AddHook(&billingModeConcurrencyBarrier{waiting: barrier.waiting})
	controllers.Go(func() { controllerResults <- firstNode.advance(ctx, f.user.Id, target, true) })
	select {
	case <-barrier.prepared:
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
	controllers.Go(func() { controllerResults <- secondNode.advance(ctx, f.user.Id, target, true) })
	type admissionResult struct {
		lease *BillingModeRequestLease
		err   error
	}
	admitted := make(chan admissionResult, 1)
	go func() {
		lease, err := secondNode.acquire(ctx, f.user.Id, "mode-new-during-cutover")
		admitted <- admissionResult{lease, err}
	}()
	select {
	case <-barrier.waiting:
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
	close(barrier.continueSwitch)
	controllers.Wait()
	require.NoError(t, <-controllerResults)
	require.NoError(t, <-controllerResults)
	result := <-admitted
	require.NoError(t, result.err, "a normal short publication waits and succeeds instead of returning 503")
	assert.Equal(t, common.BillingModeSpeedFirst, result.lease.Snapshot().Mode)
	assert.Equal(t, before.Generation+1, result.lease.Snapshot().Generation)
	var after BillingModeAccount
	require.NoError(t, DB.First(&after, f.user.Id).Error)
	assert.Equal(t, before.Generation+1, after.Generation, "two controllers publish one next generation")
	event := f.event("mode-concurrent-charge", 50)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{event})
	require.NoError(t, err)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{event})
	require.NoError(t, err)
	var wallet User
	require.NoError(t, DB.First(&wallet, f.user.Id).Error)
	assert.Equal(t, 950, wallet.Quota)
	assert.Equal(t, 1, wallet.RequestCount)
	require.NoError(t, result.lease.Release(ctx))
}

func TestBillingModeAccountPostgresPreparedRollbackRecoversWithoutClusterReadiness(t *testing.T) {
	f, r := billingModeAccountFixture(t)
	initial, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-before-rollback")
	require.NoError(t, err)
	require.NoError(t, initial.Release(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, DB.Exec(`CREATE FUNCTION billing_mode_fail_publish() RETURNS trigger LANGUAGE plpgsql AS $$
	 BEGIN IF NEW.phase = 'publishing' THEN RAISE EXCEPTION 'injected generation transaction rollback'; END IF; RETURN NEW; END $$`).Error)
	require.NoError(t, DB.Exec(`CREATE TRIGGER billing_mode_fail_publish BEFORE UPDATE ON billing_mode_accounts
	 FOR EACH ROW EXECUTE FUNCTION billing_mode_fail_publish()`).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS billing_mode_fail_publish ON billing_mode_accounts").Error)
		require.NoError(t, DB.Exec("DROP FUNCTION IF EXISTS billing_mode_fail_publish()").Error)
	})
	require.Error(t, AdvanceBillingModeAccounts(t.Context(), 16))
	var account BillingModeAccount
	require.NoError(t, DB.First(&account, f.user.Id).Error)
	assert.Equal(t, common.BillingModeStrict, account.EffectiveMode)
	assert.Equal(t, "active", account.Phase, "rollback leaves no PG marker for the Redis prepare")
	state, err := r.operate(t.Context(), account, "peek")
	require.NoError(t, err)
	assert.Equal(t, "checking", state.Phase)
	require.NoError(t, DB.Exec("DROP TRIGGER billing_mode_fail_publish ON billing_mode_accounts").Error)
	require.NoError(t, DB.Model(&SystemInstance{}).Where("node_name = ?", "billing-mode-account-fixture").Update("last_seen_at", common.GetTimestamp()-1000).Error)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	next, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-after-rollback")
	require.NoError(t, err, "a stale worker cannot strand the old mode behind its uncommitted prepare")
	assert.Equal(t, initial.Snapshot(), next.Snapshot())
	require.NoError(t, next.Release(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	final, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "mode-after-readiness-restored")
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, final.Snapshot().Mode)
	assert.Equal(t, initial.Snapshot().Generation+1, final.Snapshot().Generation)
	require.NoError(t, final.Release(t.Context()))
}

func TestBillingModeAccountPostgresMigrationFreshUpgradeAndIdempotence(t *testing.T) {
	raw := os.Getenv("TEST_MODEL_POSTGRES_DSN")
	if raw == "" {
		t.Skip("requires disposable PostgreSQL TEST_MODEL_POSTGRES_DSN")
	}
	dsn, err := url.Parse(raw)
	require.NoError(t, err)
	require.True(t, net.ParseIP(dsn.Hostname()).IsLoopback())
	for _, upgrade := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "released_schema_upgrade"}[upgrade], func(t *testing.T) {
			schema := "billing_mode_" + common.GetUUID()
			query := dsn.Query()
			query.Set("search_path", schema)
			copyDSN := *dsn
			copyDSN.RawQuery = query.Encode()
			db, err := gorm.Open(postgres.New(postgres.Config{DSN: copyDSN.String(), PreferSimpleProtocol: true}), &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
				require.NoError(t, pool.Close())
			})
			if upgrade {
				require.NoError(t, db.AutoMigrate(&User{}, &BillingFinalization{}, &SpeedBillingReceipt{}, &SpeedBillingUsageBucket{}))
				require.NoError(t, db.Create(&BillingFinalization{RequestID: "existing-liability", UserID: 91, Source: "wallet", State: BillingDeliveryUnknown, SourceHeld: 17}).Error)
			}
			require.Error(t, CheckBillingModeAccountsSchema(t.Context(), db))
			require.NoError(t, MigrateBillingModeAccounts(db))
			require.NoError(t, CheckBillingModeAccountsSchema(t.Context(), db))
			account := BillingModeAccount{UserID: 91, GateNonce: strings.Repeat("a", 48), EffectiveMode: common.BillingModeStrict,
				Generation: 7, TargetMode: common.BillingModeSpeedFirst, TargetRevision: 12, AppliedRevision: 11,
				Phase: "blocked", Blocker: "request_outcome_unknown", ActiveRequests: 1, UnknownRequests: 1}
			require.NoError(t, db.Create(&account).Error)
			require.NoError(t, MigrateBillingModeAccounts(db))
			require.NoError(t, CheckBillingModeAccountsSchema(t.Context(), db))
			var retained BillingModeAccount
			require.NoError(t, db.First(&retained, 91).Error)
			assert.Equal(t, account, retained, "repeated migration preserves outstanding ownership and its original generation")
			require.Error(t, db.Create(&account).Error, "one account retains one unique durable gate")
			if upgrade {
				var liability BillingFinalization
				require.NoError(t, db.First(&liability, "request_id = ?", "existing-liability").Error)
				assert.Equal(t, BillingDeliveryUnknown, liability.State)
				assert.Equal(t, 17, liability.SourceHeld)
			}
		})
	}
}
