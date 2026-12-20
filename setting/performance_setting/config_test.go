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

	performanceSetting.OutboundBodyReplaySeconds = 7
	syncToCommon()
	assert.Equal(t, 7, common.GetDiskCacheConfig().OutboundBodyReplaySeconds)

	performanceSetting.OutboundBodyReplaySeconds = 0
	syncToCommon()
	assert.Zero(t, common.GetDiskCacheConfig().OutboundBodyReplaySeconds)
}
