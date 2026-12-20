package performance_setting

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
)

func TestSyncToCommonFloorsGraceWhenUploadPacingIsEnabled(t *testing.T) {
	previousSetting := performanceSetting
	previousAdmission := common.GetRelayAdmissionConfig()
	t.Cleanup(func() {
		performanceSetting = previousSetting
		common.SetRelayAdmissionConfig(previousAdmission)
	})

	performanceSetting.BodyReadGraceSeconds = 0
	performanceSetting.BodyReadMinRateKB = 32
	syncToCommon()
	assert.Equal(t, time.Second, common.GetRelayAdmissionConfig().BodyReadGrace)

	performanceSetting.BodyReadMinRateKB = 0
	syncToCommon()
	assert.Zero(t, common.GetRelayAdmissionConfig().BodyReadGrace)
}

func TestSyncToCommonCopiesOutboundBodyReplayWindow(t *testing.T) {
	previousSetting := performanceSetting
	previousConfig := common.GetDiskCacheConfig()
	t.Cleanup(func() {
		performanceSetting = previousSetting
		common.SetDiskCacheConfig(previousConfig)
	})

	assert.Zero(t, previousSetting.OutboundBodyReplaySeconds)

	performanceSetting.OutboundBodyReplaySeconds = 7
	syncToCommon()
	assert.Equal(t, 7, common.GetDiskCacheConfig().OutboundBodyReplaySeconds)

	performanceSetting.OutboundBodyReplaySeconds = 0
	syncToCommon()
	assert.Zero(t, common.GetDiskCacheConfig().OutboundBodyReplaySeconds)
}

func TestSyncToCommonClampsSpeedBillingTuning(t *testing.T) {
	previousSetting := performanceSetting
	previousConfig := common.GetSpeedBillingPerformanceConfig()
	t.Cleanup(func() {
		performanceSetting = previousSetting
		common.SetSpeedBillingPerformanceConfig(previousConfig)
	})

	assert.Zero(t, previousSetting.SpeedBillingSettleLingerMs)

	performanceSetting.SpeedBillingInboxGroupCommitMs = 500
	performanceSetting.SpeedBillingSettleLingerMs = -1
	syncToCommon()
	assert.Equal(t, 50, common.GetSpeedBillingPerformanceConfig().InboxGroupCommitMs)
	assert.Zero(t, common.GetSpeedBillingPerformanceConfig().SettleLingerMs)

	performanceSetting.SpeedBillingInboxGroupCommitMs = -1
	performanceSetting.SpeedBillingSettleLingerMs = 6000
	syncToCommon()
	assert.Zero(t, common.GetSpeedBillingPerformanceConfig().InboxGroupCommitMs)
	assert.Equal(t, 5000, common.GetSpeedBillingPerformanceConfig().SettleLingerMs)
}

func TestSyncToCommonCopiesMemoryFirstDefaultAndToggle(t *testing.T) {
	previousSetting := performanceSetting
	previousConfig := common.GetDiskCacheConfig()
	t.Cleanup(func() {
		performanceSetting = previousSetting
		common.SetDiskCacheConfig(previousConfig)
	})
	assert.False(t, previousSetting.BodyMemoryFirstEnabled)

	performanceSetting.BodyMemoryFirstEnabled = true
	syncToCommon()
	assert.True(t, common.GetDiskCacheConfig().MemoryFirst)
	performanceSetting.BodyMemoryFirstEnabled = false
	syncToCommon()
	assert.False(t, common.GetDiskCacheConfig().MemoryFirst)
}
