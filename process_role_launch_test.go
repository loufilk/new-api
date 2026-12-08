package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandaloneProcessLaunchRequiresExplicitManagedProfile(t *testing.T) {
	for _, role := range []string{"gateway", "admin", "worker"} {
		for _, legacyMaster := range []bool{true, false} {
			policy, err := parseServingProcessLaunch(role, coreProcessProfile, legacyMaster, true, false)
			require.NoError(t, err)
			assert.True(t, policy.standalone())
			assert.Equal(t, role == "worker", policy.sharedWorkers())
			assert.Equal(t, role == "worker", policy.masterWorkers())
			assert.Equal(t, role == "worker", policy.billingSettlementWorker())
			assert.Equal(t, role == "gateway", policy.capabilities&capabilityGatewayIngress != 0)
			assert.Equal(t, role == "admin", policy.capabilities&capabilityControlIngress != 0)
		}
		for _, launch := range []struct {
			profile          string
			managed, desktop bool
		}{
			{"", true, false}, {"mistyped", true, false}, {coreProcessProfile, false, false}, {coreProcessProfile, true, true},
		} {
			policy, err := parseServingProcessLaunch(role, launch.profile, true, launch.managed, launch.desktop)
			require.Error(t, err)
			assert.Equal(t, servingProcessPolicy{}, policy)
		}
	}
	_, err := parseServingProcessLaunch("combined", coreProcessProfile, true, true, false)
	require.Error(t, err, "an explicit standalone profile cannot silently keep combined writers")
}
