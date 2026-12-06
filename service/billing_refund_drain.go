package service

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/internal/refunddrain"
	"github.com/bytedance/gopkg/util/gopool"
)

// ImmediateBillingRefundDrain is optional process ownership of the two
// immediate durable refund workers. It is not the periodic worker group and
// does not cover legacy, non-durable refunds or prove a safe schema cutover.
type ImmediateBillingRefundDrain struct{ tracker *refunddrain.Tracker }

// InstallImmediateBillingRefundDrain installs one owner for isolated callers.
// Normal startup publishes it with the legacy and cache owners. Install before
// admitting HTTP or starting
// producers and keep this exact owner until shutdown. It cannot be replaced or
// uninstalled, which would let late submissions escape into the old executor.
func InstallImmediateBillingRefundDrain() (*ImmediateBillingRefundDrain, error) {
	return processBillingRefundOwners.installImmediate()
}

// Drain must run after HTTP handlers, WebSockets and periodic producers join,
// but before shared pools close. A failure means the caller cannot claim those
// resources are unused. Accepted work retains its existing 5s/1s deadlines.
func (d *ImmediateBillingRefundDrain) Drain(ctx context.Context) error {
	if d == nil || d.tracker == nil || processBillingRefundOwners.immediateOwner() != d {
		return errors.New("immediate billing refund drain owner mismatch")
	}
	return d.tracker.Drain(ctx)
}

// Both callers have already persisted an exact refund_ready_v2 owner. Once
// drain admission closes, a late attempt remains with that durable owner for
// the existing recovery worker. It must not use a legacy fallback or be replayed
// here. With no explicit installation, execution is exactly the old pool path.
func submitImmediateBillingRefund(requestID string) {
	work := func() { executeBillingRefund(context.Background(), requestID) }
	if owner := processBillingRefundOwners.immediateOwner(); owner != nil {
		owner.tracker.Submit(gopool.Go, work)
		return
	}
	gopool.Go(work)
}
