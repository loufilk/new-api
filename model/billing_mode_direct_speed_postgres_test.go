package model

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The archived handover records remain evidence after fixed-speed ingress stops
// using them. Snapshot both stores so a successful startup cannot hide deletion,
// reclassification, a manufactured settlement, or a new account generation.
func directSpeedHandoverHistory(t *testing.T, gate *billingModeGateRuntime, userID int) map[string]any {
	t.Helper()
	var accounts []BillingModeAccount
	var retired []BillingModeRetiredGeneration
	var finalizations []BillingFinalization
	var resolutions []BillingHistoricalResolution
	var fence BillingModeRedisFence
	result := make(map[string]any)
	for _, record := range []struct {
		name  string
		value any
	}{
		{"accounts", &accounts},
		{"retired", &retired},
		{"finalizations", &finalizations},
		{"resolutions", &resolutions},
	} {
		require.NoError(t, DB.Where("user_id = ?", userID).Find(record.value).Error)
		result[record.name] = record.value
	}
	require.NoError(t, DB.First(&fence, 1).Error)
	result["fence"] = fence
	keys, err := common.RDB.Keys(t.Context(), gate.key(userID)+":generation:*").Result()
	require.NoError(t, err)
	keys = append(keys, gate.key(userID))
	for _, key := range keys {
		fields, err := common.RDB.HGetAll(t.Context(), key).Result()
		require.NoError(t, err)
		result[key] = fields
	}
	return result
}

func TestBillingModeDirectSpeedPostgresPreservesHistoryAndStrictGuard(t *testing.T) {
	for _, retained := range []bool{false, true} {
		t.Run(fmt.Sprintf("retained_%t", retained), func(t *testing.T) {
			f, gate := billingModeAccountFixture(t)
			request, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "direct-speed-old-unknown")
			require.NoError(t, err)
			require.NoError(t, request.MarkUnknown(t.Context(), "upstream_delivery_unknown"))
			owner := BillingFinalization{RequestID: fmt.Sprintf("direct-speed-history-%d", f.user.Id), UserID: f.user.Id,
				Source: "wallet", State: BillingSettlementReview, ActualQuota: 9}
			require.NoError(t, DB.Create(&owner).Error)
			target := setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
			if retained {
				target = retainedTarget(t)
			}
			require.NoError(t, gate.advance(t.Context(), f.user.Id, target, true))
			var account BillingModeAccount
			require.NoError(t, DB.First(&account, f.user.Id).Error)
			if retained {
				require.Equal(t, common.BillingModeSpeedFirst, account.EffectiveMode)
			} else {
				require.Equal(t, common.BillingModeStrict, account.EffectiveMode)
				require.Equal(t, "blocked", account.Phase)
			}
			resolution := BillingHistoricalResolution{RequestID: fmt.Sprintf("direct-speed-waiver-%d", f.user.Id), UserID: f.user.Id,
				CaseID: "synthetic-platform-assumption", OperatorID: f.user.Id, PriorState: BillingHeld,
				Decision: "retain_existing_debits_waive_unproved_difference", SourceEvidence: "unverified",
				OriginalSnapshot: `{"fixture":"platform-assumption"}`, SnapshotSHA256: strings.Repeat("a", 64)}
			require.NoError(t, DB.Create(&resolution).Error)
			t.Cleanup(func() {
				require.NoError(t, DB.Where("user_id = ?", f.user.Id).Delete(&BillingHistoricalResolution{}).Error)
			})
			before := directSpeedHandoverHistory(t, gate, f.user.Id)
			var walletBefore User
			require.NoError(t, DB.First(&walletBefore, f.user.Id).Error)

			cfg := common.SpeedBillingConfigSnapshot()
			cfg.Enabled, cfg.HotSwitchEnabled = true, false
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			require.NoError(t, ConfigureBillingModeGate(t.Context(), false))
			require.NoError(t, ConfigureBillingModeGate(t.Context(), false), "a restart keeps the same archived history")
			assert.Equal(t, common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst}, common.RequestBillingMode(t.Context()))
			assert.Equal(t, before, directSpeedHandoverHistory(t, gate, f.user.Id))
			var walletAfter User
			require.NoError(t, DB.First(&walletAfter, f.user.Id).Error)
			assert.Equal(t, walletBefore, walletAfter, "direct cutover does not charge or refund historical responsibilities")

			cfg.Enabled = false
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			require.ErrorContains(t, ConfigureBillingModeGate(t.Context(), false), "installed_gate_cannot_be_bypassed",
				"fixed strict still requires its original handover protocol")
		})
	}
}

func TestBillingModeDirectSpeedPostgresFirstEventDoesNotEnroll(t *testing.T) {
	f, gate := billingModeAccountFixture(t)
	setBillingModeTestTarget(t, common.BillingModeStrict, 3)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled, cfg.HotSwitchEnabled = true, false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, ConfigureBillingModeGate(t.Context(), false))
	stop, err := StartSpeedBilling(context.Background(), false)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stop(context.Background())) })
	ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingMode(t.Context()))
	require.NoError(t, err)
	assert.Equal(t, common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst}, common.RequestBillingMode(ctx))
	event := f.event("first-global", 25)
	require.NoError(t, EnqueueSpeedBilling(ctx, event))
	messages, err := common.RDB.XRange(t.Context(), cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, messages, 1)
	payload, ok := messages[0].Values["event"].(string)
	require.True(t, ok)
	var queued SpeedBillingEvent
	require.NoError(t, common.UnmarshalJsonStr(payload, &queued))
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{queued})
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingBatchResult{Applied: 1, Quota: 25}, result)
	var accountCount int64
	require.NoError(t, DB.Model(&BillingModeAccount{}).Where("user_id = ?", f.user.Id).Count(&accountCount).Error)
	assert.Zero(t, accountCount, "a new account never receives a temporary strict registration")
	exists, err := common.RDB.Exists(t.Context(), gate.key(f.user.Id)).Result()
	require.NoError(t, err)
	assert.Zero(t, exists, "new speed events do not create a handover gate")
	var wallet User
	require.NoError(t, DB.First(&wallet, f.user.Id).Error)
	assert.Equal(t, 975, wallet.Quota)
}

func TestBillingModeDirectSpeedPostgresRecoversOldPELAndTaskCorrection(t *testing.T) {
	f, gate := billingModeAccountFixture(t)
	initial, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "direct-speed-old-enrollment")
	require.NoError(t, err)
	require.NoError(t, initial.Release(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 1)
	require.NoError(t, AdvanceBillingModeAccounts(t.Context(), 16))
	old := f.event("old-pel", 30)
	old.Hold, err = SpeedBillingReserve(t.Context(), SpeedBillingReserveRequest{RequestID: old.RequestID,
		UserID: f.user.Id, TokenID: f.key.Id, Quota: 30, Balance: 1000, TokenBalance: 10000})
	require.NoError(t, err)
	require.True(t, old.Hold.Reserved)
	stop, err := StartSpeedBilling(context.Background(), false)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	require.NoError(t, EnqueueSpeedBilling(t.Context(), old))
	cfg := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.RDB.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	deliveries, err := common.RDB.XReadGroup(t.Context(), &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer,
		Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Len(t, deliveries[0].Messages, 1)
	pending, err := common.RDB.XPending(t.Context(), cfg.Stream, cfg.Group).Result()
	require.NoError(t, err)
	require.EqualValues(t, 1, pending.Count)
	require.NoError(t, stop(t.Context()))
	before := directSpeedHandoverHistory(t, gate, f.user.Id)

	cfg.Enabled, cfg.HotSwitchEnabled = true, false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, ConfigureBillingModeGate(t.Context(), false))
	consumerStop, err := StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	stop = consumerStop
	require.Eventually(t, func() bool {
		var count int64
		return DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", old.EventID).Count(&count).Error == nil && count == 1 &&
			common.RDB.XLen(t.Context(), cfg.Stream).Val() == 0
	}, 5*time.Second, 10*time.Millisecond)
	pending, err = common.RDB.XPending(t.Context(), cfg.Stream, cfg.Group).Result()
	require.NoError(t, err)
	assert.Zero(t, pending.Count)
	held, err := common.RDB.HExists(t.Context(), speedBillingHoldKeys(f.user.Id)[0], old.RequestID).Result()
	require.NoError(t, err)
	assert.False(t, held, "the old temporary hold is released after its original charge commits")

	// A persisted task can replay its initial spend and produce a new terminal
	// correction after cutover. That correction has no old gate event member.
	correction := old
	correction.EventID += ":terminal"
	correction.Quota, correction.Adjustment, correction.Hold = -10, true, SpeedBillingHold{}
	correction.PromptTokens, correction.CompletionTokens = 0, 0
	correction.CacheReadTokens, correction.CacheCreationTokens = 0, 0
	fresh := f.event("after-global", 25)
	for _, event := range []SpeedBillingEvent{old, correction, fresh} {
		require.NoError(t, EnqueueSpeedBilling(t.Context(), event))
	}
	require.Eventually(t, func() bool {
		var count int64
		return DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Count(&count).Error == nil && count == 3 &&
			common.RDB.XLen(t.Context(), cfg.Stream).Val() == 0
	}, 5*time.Second, 10*time.Millisecond)
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{old, correction, fresh})
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingBatchResult{Duplicates: 3}, result)
	var wallet User
	require.NoError(t, DB.First(&wallet, f.user.Id).Error)
	assert.Equal(t, 955, wallet.Quota, "one old spend, its source refund, and one new spend are each applied once")
	assert.Equal(t, 45, wallet.UsedQuota)
	assert.Equal(t, 2, wallet.RequestCount)
	assert.Equal(t, before, directSpeedHandoverHistory(t, gate, f.user.Id), "the old handover record remains archived during normal speed recovery")
}

func TestBillingModeDirectSpeedPostgresIgnoresStoredTargetWithoutRewritingIt(t *testing.T) {
	_, _ = billingModeAccountFixture(t)
	old := setBillingModeTestTarget(t, common.BillingModeStrict, 9)
	var before Option
	require.NoError(t, DB.Where(&Option{Key: BillingModeControlOptionKey}).First(&before).Error)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled, cfg.HotSwitchEnabled = true, false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, ConfigureBillingModeGate(t.Context(), false))
	control, err := GetBillingModeControl(t.Context())
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, control.TargetMode)
	assert.Equal(t, control, BillingModeControlSnapshot(), "a cached strict target cannot override fixed-speed ingress")
	require.NoError(t, ReloadBillingModeControl(t.Context()))
	assert.Equal(t, control, BillingModeControlSnapshot())
	assert.Equal(t, common.BillingModeSpeedFirst, BillingModeRuntimeStatus().TargetMode)
	var after Option
	require.NoError(t, DB.Where(&Option{Key: BillingModeControlOptionKey}).First(&after).Error)
	assert.Equal(t, before, after, "the previous target remains available as historical configuration")

	// A fresh strict runtime retains its prior configuration contract. This
	// fixed-speed exception must not silently override a stored speed target.
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	billingModeControl.Store(&old)
	strict, err := GetBillingModeControl(t.Context())
	require.NoError(t, err)
	assert.Equal(t, old, strict)
	require.NoError(t, ReloadBillingModeControl(t.Context()))
	setBillingModeTestTarget(t, common.BillingModeSpeedFirst, 10)
	require.ErrorIs(t, ReloadBillingModeControl(t.Context()), ErrBillingModeUnavailable)
	cfg.HotSwitchEnabled = true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, ReloadBillingModeControl(t.Context()), "the original hot-switch control remains available when explicitly enabled")
}
