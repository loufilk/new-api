package model

import (
	"context"
	"sync/atomic"
)

type billingRequestLockContextKey struct{}

// BillingRequestLockObservation counts successful explicit financial row-lock
// acquisitions at their actual call sites. It is diagnostic state, never
// authority to reserve, dispatch, settle or release money.
type BillingRequestLockObservation struct {
	wallet atomic.Int64
	token  atomic.Int64
}

func WithBillingRequestLockObservation(ctx context.Context) (context.Context, *BillingRequestLockObservation) {
	observation := &BillingRequestLockObservation{}
	return context.WithValue(ctx, billingRequestLockContextKey{}, observation), observation
}

func RecordBillingRootLock(ctx context.Context, wallet bool) {
	if ctx == nil {
		return
	}
	if o, ok := ctx.Value(billingRequestLockContextKey{}).(*BillingRequestLockObservation); ok && o != nil {
		if wallet {
			o.wallet.Add(1)
		} else {
			o.token.Add(1)
		}
	}
}

func (o *BillingRequestLockObservation) Counts() (wallet, token int64) {
	if o == nil {
		return 0, 0
	}
	return o.wallet.Load(), o.token.Load()
}
