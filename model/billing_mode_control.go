package model

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	BillingModeControlOptionKey = "billing_mode_control"
	SyncTopicBillingMode        = "billing_mode"
	BillingModeCapability       = 2
)

var (
	ErrBillingModeRevisionConflict = errors.New("Billing mode changed; refresh and try again.")
	ErrBillingModeUnavailable      = errors.New("Billing mode switching is not ready on this node.")
	ErrBillingModeClusterNotReady  = errors.New("Billing mode switching requires ready gateways and workers on every active node.")
	ErrBillingModeControlInvalid   = errors.New("Invalid billing mode configuration.")
	billingModeControl             atomic.Pointer[BillingModeControl]
	billingModeRuntime             atomic.Pointer[BillingModeNodeAcknowledgment]
)

// BillingModeControl is the durable target for new account transitions. Its
// revision does not imply that outstanding requests or accounts have moved.
type BillingModeControl struct {
	RetainStrict bool   `json:"retain_strict_responsibilities,omitempty"`
	TargetMode   string `json:"target_mode"`
	Revision     int64  `json:"revision"`
	UpdatedAt    int64  `json:"updated_at"`
	UpdatedBy    int    `json:"updated_by"`
}

// BillingModeNodeAcknowledgment is explicit: old nodes that omit this value
// cannot be treated as capable or as having applied a control revision.
type BillingModeNodeAcknowledgment struct {
	Capability       int    `json:"capability"`
	RuntimeReady     bool   `json:"runtime_ready"`
	ProcessRole      string `json:"process_role"`
	GatewayIngress   bool   `json:"gateway_ingress"`
	SettlementWorker bool   `json:"settlement_worker"`
	TargetMode       string `json:"target_mode"`
	ControlRevision  int64  `json:"control_revision"`
	Reason           string `json:"reason,omitempty"`
}

type BillingModeNodeStatus struct {
	NodeName         string `json:"node_name"`
	Online           bool   `json:"online"`
	Capable          bool   `json:"capable"`
	RuntimeReady     bool   `json:"runtime_ready"`
	Ready            bool   `json:"ready"`
	ProcessRole      string `json:"process_role"`
	GatewayIngress   bool   `json:"gateway_ingress"`
	SettlementWorker bool   `json:"settlement_worker"`
	AppliedMode      string `json:"applied_mode"`
	AppliedRevision  int64  `json:"applied_revision"`
	Reason           string `json:"reason,omitempty"`
}

func defaultBillingModeControl() BillingModeControl {
	mode := common.BillingModeStrict
	if common.SpeedBillingEnabled() {
		mode = common.BillingModeSpeedFirst
	}
	return BillingModeControl{TargetMode: mode}
}

func BillingModeControlSnapshot() BillingModeControl {
	if common.SpeedBillingEnabled() && !common.BillingHotSwitchEnabled() {
		return defaultBillingModeControl()
	}
	if state := billingModeControl.Load(); state != nil {
		return *state
	}
	return defaultBillingModeControl()
}

func GetBillingModeControl(ctx context.Context) (BillingModeControl, error) {
	if ctx == nil || ctx.Err() != nil {
		return BillingModeControl{}, ErrBillingModeUnavailable
	}
	if common.SpeedBillingEnabled() && !common.BillingHotSwitchEnabled() {
		return defaultBillingModeControl(), nil
	}
	if DB == nil {
		return BillingModeControl{}, ErrBillingModeUnavailable
	}
	return readBillingModeControl(DB.WithContext(ctx))
}

func readBillingModeControl(db *gorm.DB) (BillingModeControl, error) {
	var option Option
	result := db.Where(&Option{Key: BillingModeControlOptionKey}).Limit(1).Find(&option)
	if result.Error != nil {
		return BillingModeControl{}, result.Error
	}
	if result.RowsAffected == 0 {
		return defaultBillingModeControl(), nil
	}
	var state BillingModeControl
	if common.UnmarshalJsonStr(option.Value, &state) != nil ||
		(state.TargetMode != common.BillingModeStrict && state.TargetMode != common.BillingModeSpeedFirst) ||
		state.Revision <= 0 || state.Revision > common.MaxWalletQuota || state.UpdatedAt <= 0 || state.UpdatedBy <= 0 {
		return BillingModeControl{}, ErrBillingModeControlInvalid
	}
	return state, nil
}

func ReloadBillingModeControl(ctx context.Context) error {
	if common.SpeedBillingEnabled() && !common.BillingHotSwitchEnabled() {
		// Stored revisions belong to the retired account handover. Keep them
		// as history without allowing a notification to change fixed speed.
		if ctx == nil || ctx.Err() != nil {
			return ErrBillingModeUnavailable
		}
		return nil
	}
	next, err := GetBillingModeControl(ctx)
	if err != nil {
		return err
	}
	if !common.BillingHotSwitchEnabled() && next.TargetMode != defaultBillingModeControl().TargetMode {
		return ErrBillingModeUnavailable
	}
	for {
		current := billingModeControl.Load()
		if current != nil && next.Revision < current.Revision {
			return nil
		}
		if current != nil && next.Revision == current.Revision && (next.TargetMode != current.TargetMode || next.RetainStrict != current.RetainStrict) {
			return ErrBillingModeControlInvalid
		}
		if billingModeControl.CompareAndSwap(current, &next) {
			return nil
		}
	}
}

// The composition root supplies actual process capabilities, after choosing
// its profile. No request or admin payload can claim runtime readiness.
func SetBillingModeRuntimeCapabilities(role string, gateway, worker bool) {
	for {
		current := billingModeRuntime.Load()
		next := BillingModeNodeAcknowledgment{}
		if current != nil {
			next = *current
		}
		next.ProcessRole, next.GatewayIngress, next.SettlementWorker = role, gateway, worker
		if billingModeRuntime.CompareAndSwap(current, &next) {
			return
		}
	}
}

func SetBillingModeRuntimeReady(ready bool, reason string) {
	for {
		current := billingModeRuntime.Load()
		next := BillingModeNodeAcknowledgment{}
		if current != nil {
			next = *current
		}
		next.RuntimeReady, next.Reason = ready, reason
		if billingModeRuntime.CompareAndSwap(current, &next) {
			return
		}
	}
}

func BillingModeRuntimeStatus() BillingModeNodeAcknowledgment {
	status := BillingModeNodeAcknowledgment{}
	if state := billingModeRuntime.Load(); state != nil {
		status = *state
	}
	if common.BillingHotSwitchEnabled() {
		status.Capability = BillingModeCapability
	} else {
		status.RuntimeReady = false
		status.Reason = "Billing mode switching is not enabled on this node."
	}
	control := BillingModeControlSnapshot()
	status.TargetMode, status.ControlRevision = control.TargetMode, control.Revision
	return status
}

func GetBillingModeNodes(ctx context.Context, control BillingModeControl) ([]BillingModeNodeStatus, bool, error) {
	if DB == nil || ctx == nil || ctx.Err() != nil {
		return nil, false, ErrBillingModeUnavailable
	}
	return billingModeNodes(DB.WithContext(ctx), control)
}

func billingModeNodes(db *gorm.DB, control BillingModeControl) ([]BillingModeNodeStatus, bool, error) {
	var instances []SystemInstance
	if err := db.Order("node_name").Find(&instances).Error; err != nil {
		return nil, false, err
	}
	nodes := make([]BillingModeNodeStatus, 0, len(instances))
	ready, gateway, worker := true, false, false
	for _, instance := range instances {
		var info struct {
			Sync map[string]struct {
				AppliedAt   int64                          `json:"applied_at"`
				Error       string                         `json:"error"`
				BillingMode *BillingModeNodeAcknowledgment `json:"billing_mode"`
			} `json:"sync"`
		}
		if common.UnmarshalJsonStr(instance.Info, &info) != nil {
			info.Sync = nil
		}
		topic, present := info.Sync[SyncTopicBillingMode]
		node := BillingModeNodeStatus{NodeName: instance.NodeName,
			Online: common.GetTimestamp()-instance.LastSeenAt <= SystemInstanceStaleAfterSeconds,
			Reason: "Node has not reported billing mode capability."}
		if present && topic.BillingMode != nil {
			ack := topic.BillingMode
			node.Capable = ack.Capability == BillingModeCapability
			node.RuntimeReady = ack.RuntimeReady
			node.ProcessRole, node.GatewayIngress, node.SettlementWorker = ack.ProcessRole, ack.GatewayIngress, ack.SettlementWorker
			node.AppliedMode, node.AppliedRevision = ack.TargetMode, ack.ControlRevision
			node.Ready = node.Capable && ack.RuntimeReady && topic.AppliedAt > 0 && topic.Error == "" &&
				ack.ControlRevision == control.Revision && ack.TargetMode == control.TargetMode &&
				slices.Contains([]string{"combined", "gateway", "admin", "worker"}, ack.ProcessRole)
			node.Reason = ack.Reason
			if topic.Error != "" {
				node.Reason = "Node could not apply the billing mode configuration."
			} else if !node.Ready && node.Reason == "" {
				node.Reason = "Waiting for this node to apply the billing mode configuration."
			}
		}
		if !node.Online {
			node.Ready = false
			node.Reason = "Offline node must reconnect or be retired after its process has stopped."
		}
		ready = ready && node.Ready
		gateway = gateway || node.Ready && node.GatewayIngress
		worker = worker || node.Ready && node.SettlementWorker
		nodes = append(nodes, node)
	}
	return nodes, ready && gateway && worker, nil
}

// UpdateBillingModeControl serializes the first write and concurrent CAS
// writers on the permanent topic lock. The target and its notification either
// both commit or both roll back; generic option writes cannot reach this key.
func UpdateBillingModeControl(ctx context.Context, mode string, expected int64, actor int) (BillingModeControl, error) {
	if (mode != common.BillingModeStrict && mode != common.BillingModeSpeedFirst) || expected < 0 || actor <= 0 {
		return BillingModeControl{}, ErrBillingModeControlInvalid
	}
	local := BillingModeRuntimeStatus()
	if DB == nil || ctx == nil || ctx.Err() != nil || !local.RuntimeReady || local.Capability != BillingModeCapability {
		return BillingModeControl{}, ErrBillingModeUnavailable
	}
	var next BillingModeControl
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		topic := SystemSyncTopic{Topic: SyncTopicBillingMode}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&topic).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("topic = ?", topic.Topic).First(&topic).Error; err != nil {
			return err
		}
		current, err := readBillingModeControl(tx)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return ErrBillingModeRevisionConflict
		}
		next = current
		if current.TargetMode == mode {
			return nil
		}
		_, ready, err := billingModeNodes(tx, current)
		if err != nil {
			return err
		}
		if !ready || local.ControlRevision != current.Revision || local.TargetMode != current.TargetMode {
			return ErrBillingModeClusterNotReady
		}
		if current.Revision >= common.MaxWalletQuota {
			return ErrBillingModeControlInvalid
		}
		next = BillingModeControl{RetainStrict: current.RetainStrict, TargetMode: mode, Revision: current.Revision + 1, UpdatedAt: common.GetTimestamp(), UpdatedBy: actor}
		wire, err := common.Marshal(next)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&Option{Key: BillingModeControlOptionKey, Value: string(wire)}).Error; err != nil {
			return err
		}
		return bumpSyncTopic(tx, SyncTopicBillingMode)
	})
	return next, err
}
