package main

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/extension"
)

const (
	processRoleEnv           = "NEWAPI_PROCESS_ROLE"
	processProfileEnv        = "NEWAPI_PROCESS_PROFILE"
	coreProcessProfile       = "core-v1"
	speedProcessProfile      = "speed-v1"
	adminReadIngressEnv      = "NEWAPI_ADMIN_READ_INGRESS"
	adminReadIngressBindHost = "127.0.0.1"
)

type adminReadIngressLaunch struct {
	role, nodeType                string
	bindAddress, fallbackHost     string
	managedServe, hasDesktopProof bool
}

// A narrow ingress pilot does not assign workers, change the database role or
// enable a standalone process. Keep combined startup exactly unchanged when off.
func parseAdminReadIngress(raw string, launch adminReadIngressLaunch) (bool, error) {
	switch raw {
	case "", "off":
		return false, nil
	case "isolated-aggregate":
		if launch.role != "combined" || launch.nodeType != "slave" || !launch.managedServe ||
			launch.bindAddress != adminReadIngressBindHost || (launch.fallbackHost != "" && launch.fallbackHost != launch.bindAddress) || launch.hasDesktopProof {
			return false, errors.New(adminReadIngressEnv + ": requires explicit combined slave, managed serve, literal 127.0.0.1 bind and no desktop startup proof")
		}
		return true, nil
	default:
		return false, errors.New(adminReadIngressEnv + ": invalid ingress policy; leave it unset or use off")
	}
}

type servingProcessCapability uint8

const (
	// Combined owns both ingress families; standalone ownership is explicit.
	capabilityGatewayIngress servingProcessCapability = 1 << iota
	capabilityControlIngress
	// Local refresh, subscriber and buffer drain duties belong to every writer.
	capabilityProcessLifecycle
	// Referrals, wallet source maintenance, extensions and the support outbox
	// currently run on both masters and slaves; their storage owns deduplication.
	capabilitySharedDurableWorkers
	// Settlement recovery, scheduled tasks and provider hooks still use the
	// existing master guard. This capability does not authorize migration.
	capabilityLegacyMasterDuties
)

type servingProcessPolicy struct {
	role         string
	profile      string
	capabilities servingProcessCapability
}

// The legacy entry point keeps combined NODE_TYPE behavior unchanged. The
// standalone contract requires a separate, explicit launch profile.
func parseServingProcessPolicy(raw string, legacyMaster bool) (servingProcessPolicy, error) {
	switch raw {
	case "", "combined":
		capabilities := capabilityGatewayIngress | capabilityControlIngress | capabilityProcessLifecycle | capabilitySharedDurableWorkers
		if legacyMaster {
			capabilities |= capabilityLegacyMasterDuties
		}
		return servingProcessPolicy{role: "combined", capabilities: capabilities}, nil
	case "gateway", "admin", "worker":
		return servingProcessPolicy{}, errors.New(processRoleEnv + ": standalone gateway/admin/worker roles are not supported; use combined or leave it unset")
	default:
		// Never echo the raw value: operators can accidentally put a secret in
		// the wrong environment variable.
		return servingProcessPolicy{}, errors.New(processRoleEnv + ": invalid role; use combined or leave it unset")
	}
}

func parseServingProcessLaunch(role, profile string, legacyMaster, managedServe, desktop bool) (servingProcessPolicy, error) {
	if profile == "" {
		return parseServingProcessPolicy(role, legacyMaster)
	}
	if profile != coreProcessProfile && profile != speedProcessProfile {
		return servingProcessPolicy{}, errors.New(processProfileEnv + ": invalid process profile")
	}
	if profile == speedProcessProfile && !common.SpeedBillingEnabled() {
		return servingProcessPolicy{}, errors.New("speed-v1 requires BILLING_MODE=speed_first")
	}
	if profile == coreProcessProfile && common.SpeedBillingEnabled() {
		return servingProcessPolicy{}, errors.New("core-v1 requires BILLING_MODE=strict; use speed-v1 for speed billing")
	}
	if desktop || profile == coreProcessProfile && !managedServe {
		return servingProcessPolicy{}, errors.New(processProfileEnv + ": standalone profiles require no desktop startup proof; core-v1 also requires managed serve")
	}
	policy := servingProcessPolicy{role: role, profile: profile, capabilities: capabilityProcessLifecycle}
	switch extension.ProcessRole(role) {
	case extension.ProcessGateway:
		policy.capabilities |= capabilityGatewayIngress
	case extension.ProcessAdmin:
		policy.capabilities |= capabilityControlIngress
	case extension.ProcessWorker:
		policy.capabilities |= capabilitySharedDurableWorkers | capabilityLegacyMasterDuties
	default:
		return servingProcessPolicy{}, errors.New(processRoleEnv + ": standalone profiles require gateway, admin or worker")
	}
	return policy, nil
}

func (p servingProcessPolicy) standalone() bool {
	return p.profile == coreProcessProfile || p.profile == speedProcessProfile
}

func (p servingProcessPolicy) sharedWorkers() bool {
	return p.capabilities&capabilitySharedDurableWorkers != 0
}

func (p servingProcessPolicy) masterWorkers() bool {
	return p.capabilities&capabilityLegacyMasterDuties != 0
}

func (p servingProcessPolicy) billingSettlementWorker() bool {
	return p.sharedWorkers() && p.masterWorkers()
}

func (p servingProcessPolicy) description() string {
	names := make([]string, 0, 5)
	for _, item := range [...]struct {
		capability servingProcessCapability
		name       string
	}{
		{capabilityGatewayIngress, "gateway-http"},
		{capabilityControlIngress, "control-http"},
		{capabilityProcessLifecycle, "local-lifecycle-and-drain"},
		{capabilitySharedDurableWorkers, "shared-durable-workers"},
		{capabilityLegacyMasterDuties, "legacy-master-duties"},
	} {
		if p.capabilities&item.capability != 0 {
			names = append(names, item.name)
		}
	}
	return "serving process role=" + p.role + " profile=" + p.profile + " capabilities=" + strings.Join(names, ",")
}
