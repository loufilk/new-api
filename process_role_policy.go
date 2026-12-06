package main

import (
	"errors"
	"strings"
)

const (
	processRoleEnv           = "NEWAPI_PROCESS_ROLE"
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
	// The router currently mounts both families together.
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
	capabilities servingProcessCapability
}

// parseServingProcessPolicy classifies the existing combined serving process.
// Capability bits are descriptive, not switches: do not gate any worker or
// route on them until drain, safe takeover and cross-node consistency exist.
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
	return "serving process role=" + p.role + " capabilities=" + strings.Join(names, ",")
}
