package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeedBillingConfigurationValidatesRecoveryInStrictMode(t *testing.T) {
	old := SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, SetSpeedBillingConfig(old)) })
	t.Setenv("BILLING_MODE", "strict")
	t.Setenv("SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS", "131072")
	require.NoError(t, ConfigureSpeedBillingFromEnv())
	valid := SpeedBillingConfigSnapshot()
	assert.False(t, valid.Enabled)
	assert.Equal(t, 131072, valid.OutputEstimateTokens)
	for _, test := range []struct{ name, value string }{
		{"SPEED_BILLING_WORKERS", "0"},
		{"SPEED_BILLING_FLUSH_INTERVAL", "0s"},
		{"SPEED_BILLING_HOLD_TTL", "1ns"},
		{"SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS", "-1"},
		{"SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS", "2147483647"},
	} {
		t.Run(test.name+"="+test.value, func(t *testing.T) {
			t.Setenv(test.name, test.value)
			require.Error(t, ConfigureSpeedBillingFromEnv())
			assert.Equal(t, valid, SpeedBillingConfigSnapshot())
		})
	}
}

func TestBillingHotSwitchKeepsStrictStartupAndPreparesSpeedRuntime(t *testing.T) {
	old := SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, SetSpeedBillingConfig(old)) })
	t.Setenv("BILLING_MODE", "strict")
	t.Setenv("BILLING_HOT_SWITCH_ENABLED", "true")
	require.NoError(t, ConfigureSpeedBillingFromEnv())
	assert.False(t, SpeedBillingEnabled(), "startup policy must not become the dynamic target")
	assert.True(t, BillingHotSwitchEnabled())
	assert.True(t, SpeedBillingRuntimeEnabled(), "the writer and consumer must exist before the first switch")
	valid := SpeedBillingConfigSnapshot()
	t.Setenv("BILLING_MODE", "speed_first")
	require.ErrorContains(t, ConfigureSpeedBillingFromEnv(), "strict")
	assert.Equal(t, valid, SpeedBillingConfigSnapshot())
	t.Setenv("BILLING_MODE", "strict")
	t.Setenv("BILLING_HOT_SWITCH_ENABLED", "enable")
	require.ErrorContains(t, ConfigureSpeedBillingFromEnv(), "boolean")
	assert.Equal(t, valid, SpeedBillingConfigSnapshot())
	t.Setenv("BILLING_HOT_SWITCH_ENABLED", "false")
	require.NoError(t, ConfigureSpeedBillingFromEnv())
	assert.False(t, BillingHotSwitchEnabled())
	assert.False(t, SpeedBillingRuntimeEnabled())
}
