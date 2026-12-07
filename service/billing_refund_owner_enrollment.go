package service

import (
	"errors"

	"github.com/QuantumNous/new-api/internal/localwriterowners"
	"github.com/QuantumNous/new-api/internal/refunddrain"
)

var (
	errImmediateBillingRefundDrainInstalled = errors.New("immediate billing refund drain already installed")
	errPairedBillingRefundDrainsInstalled   = errors.New("paired billing refund drains require both owner slots empty")

	immediateRefundSlot = localwriterowners.NewSlot[ImmediateBillingRefundDrain](localwriterowners.ImmediateRefund)
	legacyRefundSlot    = localwriterowners.NewSlot[LegacyRefundDrain](localwriterowners.LegacyRefund)
)

type billingRefundOwnerRegistry struct {
	registry *localwriterowners.Registry
}

// A nil local registry selects the sealed process registry; tests explicitly
// supply their own isolated registry.
var processBillingRefundOwners billingRefundOwnerRegistry

func (r *billingRefundOwnerRegistry) publish(bindings ...localwriterowners.Binding) error {
	if r.registry == nil {
		return localwriterowners.PublishProcess(bindings...)
	}
	return r.registry.Publish(bindings...)
}

// InstallPairedBillingRefundDrains atomically installs both local refund
// owners in a fresh process, before any producer. An occupied slot leaves both
// slots untouched. There is no uninstall, replacement, takeover or fallback.
// This API does not prove that other writers ended, callbacks settled or
// shared resources can be closed. The auth cache slot is not modified.
// Normal startup prepares these owners and atomically publishes them with the
// user cache hydration owner.
func InstallPairedBillingRefundDrains() (*ImmediateBillingRefundDrain, *LegacyRefundDrain, error) {
	return processBillingRefundOwners.installPair()
}

// PreparePairedBillingRefundDrains creates local owners and their opaque slots
// without installing them. An isolated composition root may publish these
// together with cache ownership before starting any producer.
func PreparePairedBillingRefundDrains() (*ImmediateBillingRefundDrain, *LegacyRefundDrain, [2]localwriterowners.Binding) {
	immediate := &ImmediateBillingRefundDrain{tracker: refunddrain.New()}
	legacy := &LegacyRefundDrain{}
	return immediate, legacy, [2]localwriterowners.Binding{immediateRefundSlot.Prepare(immediate), legacyRefundSlot.Prepare(legacy)}
}

func (r *billingRefundOwnerRegistry) installPair() (*ImmediateBillingRefundDrain, *LegacyRefundDrain, error) {
	immediate, legacy, bindings := PreparePairedBillingRefundDrains()
	if err := r.publish(bindings[:]...); err != nil {
		return nil, nil, errPairedBillingRefundDrainsInstalled
	}
	return immediate, legacy, nil
}

// The original individual constructors still allow an independent companion
// owner. A conflicting pair publication cannot partially fill either slot.
func (r *billingRefundOwnerRegistry) installImmediate() (*ImmediateBillingRefundDrain, error) {
	owner := &ImmediateBillingRefundDrain{tracker: refunddrain.New()}
	if err := r.publish(immediateRefundSlot.Prepare(owner)); err != nil {
		return nil, errImmediateBillingRefundDrainInstalled
	}
	return owner, nil
}

func (r *billingRefundOwnerRegistry) installLegacy() (*LegacyRefundDrain, error) {
	owner := &LegacyRefundDrain{}
	if err := r.publish(legacyRefundSlot.Prepare(owner)); err != nil {
		return nil, errLegacyRefundDrainOwner
	}
	return owner, nil
}

func (r *billingRefundOwnerRegistry) immediateOwner() *ImmediateBillingRefundDrain {
	if r.registry == nil {
		return immediateRefundSlot.LoadProcess()
	}
	return immediateRefundSlot.Load(r.registry)
}

func (r *billingRefundOwnerRegistry) legacyOwner() *LegacyRefundDrain {
	if r.registry == nil {
		return legacyRefundSlot.LoadProcess()
	}
	return legacyRefundSlot.Load(r.registry)
}
