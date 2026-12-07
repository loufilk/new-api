package common

import "os"

const IM21RolloutModeEnv = "CORE_IM21_ROLLOUT_MODE"

var ErrIM21RolloutLocked = NewMessage("This change is locked until the im.21 rollout is complete.")

// The speed profile includes the current pricing and account configuration
// schema. Strict deployments retain their explicit rollout activation.
func IM21RolloutActive() bool {
	return SpeedBillingEnabled() || os.Getenv(IM21RolloutModeEnv) == "active"
}
