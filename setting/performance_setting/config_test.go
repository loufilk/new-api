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
