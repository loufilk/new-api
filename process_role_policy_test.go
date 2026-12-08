package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestServingProcessPolicyDefaultPreservesLegacyRoles(t *testing.T) {
	const everyServingNode = capabilityGatewayIngress | capabilityControlIngress | capabilityProcessLifecycle | capabilitySharedDurableWorkers
	for _, tt := range []struct {
		name         string
		master       bool
		capabilities servingProcessCapability
	}{
		{"master", true, everyServingNode | capabilityLegacyMasterDuties},
		{"slave", false, everyServingNode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			implicit, err := parseServingProcessPolicy("", tt.master)
			if err != nil {
				t.Fatal(err)
			}
			explicit, err := parseServingProcessPolicy("combined", tt.master)
			if err != nil {
				t.Fatal(err)
			}
			if implicit != explicit || implicit.role != "combined" || implicit.capabilities != tt.capabilities {
				t.Fatalf("unexpected serving policy: implicit=%+v explicit=%+v", implicit, explicit)
			}
			if strings.Contains(implicit.description(), "legacy-master-duties") != tt.master {
				t.Fatalf("wrong master classification: %q", implicit.description())
			}
			assert.Equal(t, tt.master, implicit.billingSettlementWorker(), "only a combined master can acknowledge both settlement engines")
		})
	}
}

func TestServingProcessPolicyRejectsUnsupportedOrMistypedRole(t *testing.T) {
	for _, value := range []string{"gateway", "admin", "worker", "Combined", " combined ", "masetr", "sensitive-placeholder"} {
		t.Run(value, func(t *testing.T) {
			for _, master := range []bool{false, true} {
				policy, err := parseServingProcessPolicy(value, master)
				if policy != (servingProcessPolicy{}) || err == nil || !strings.Contains(err.Error(), processRoleEnv) {
					t.Fatalf("invalid profile not rejected: policy=%+v err=%v", policy, err)
				}
				if value == "sensitive-placeholder" && strings.Contains(err.Error(), value) {
					t.Fatalf("invalid profile value echoed in the error: %v", err)
				}
			}
		})
	}
}
