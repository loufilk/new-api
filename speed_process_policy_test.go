package main

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestSpeedProcessRolesUseIndependentWorkerOwnership(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	cfg := common.DefaultSpeedBillingConfig()
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	for _, role := range []string{"gateway", "admin", "worker"} {
		p, err := parseServingProcessLaunch(role, speedProcessProfile, false, false, false)
		require.NoError(t, err)
		require.True(t, p.standalone())
		require.Equal(t, role == "worker", p.sharedWorkers())
		require.Equal(t, role == "worker", p.masterWorkers())
		require.Equal(t, role == "gateway", p.capabilities&capabilityGatewayIngress != 0)
		require.Equal(t, role == "admin", p.capabilities&capabilityControlIngress != 0)
		_, err = parseServingProcessLaunch(role, coreProcessProfile, false, true, false)
		require.ErrorContains(t, err, "core-v1 requires BILLING_MODE=strict")
	}
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	_, err := parseServingProcessLaunch("gateway", speedProcessProfile, false, false, false)
	require.Error(t, err)
}
