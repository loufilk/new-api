package main

import (
	"context"

	"github.com/QuantumNous/new-api/internal/localwriterowners"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// Install before extension hooks, database initialization and HTTP admission.
// All three owners publish atomically and remain installed for this process.
func newServingApplicationRuntime() (*applicationRuntime, error) {
	hydration, authBinding := model.PrepareUserAuthCacheHydrationDrain()
	immediate, legacy, refundBindings := service.PreparePairedBillingRefundDrains()
	app := newApplicationRuntime()
	app.refundDrain = &runtimeLocalDrains{
		legacy:    func(ctx context.Context) error { _, err := legacy.Drain(ctx); return err },
		immediate: immediate.Drain,
		hydration: hydration.Drain,
	}
	if err := localwriterowners.PublishProcess(refundBindings[0], refundBindings[1], authBinding); err != nil {
		return nil, err
	}
	return app, nil
}

// Legacy refunds can enqueue cache children. Join both refund families before
// sealing hydration; every stage shares the caller's shutdown deadline.
type runtimeLocalDrains struct {
	legacy, immediate, hydration func(context.Context) error
}

func (d *runtimeLocalDrains) Drain(ctx context.Context) error {
	for _, drain := range []func(context.Context) error{d.legacy, d.immediate, d.hydration} {
		if err := runtimeFinalizationBudgetError(ctx); err != nil {
			return err
		}
		if err := drain(ctx); err != nil {
			return err
		}
	}
	return runtimeFinalizationBudgetError(ctx)
}
