package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"runtime"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/wsmanager"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
)

type applicationRuntime struct {
	gate              *lifecycle.Gate
	workers           *lifecycle.Group
	pluginRefresh     *lifecycle.Group
	profileServer     *http.Server
	refundDrain       interface{ Drain(context.Context) error }
	writerObservation *runtimeWriterObservation
	billingBatchStop  func(context.Context) error
	fundedLaneStop    func(context.Context) error
	speedBillingStop  func(context.Context) error
	speedLogStop      func(context.Context) error
}

func newApplicationRuntime() *applicationRuntime {
	return &applicationRuntime{gate: lifecycle.NewGate(), workers: lifecycle.NewGroup()}
}

// This constructor is only an explicit isolated-pilot binding. Normal startup
// uses newServingApplicationRuntime to join both refund families and hydration.
// Construction must precede all handlers and background producers so no work
// can enter the unowned pool before the process-lifetime owner is installed.
func newApplicationRuntimeWithImmediateRefundDrain() (*applicationRuntime, error) {
	owner, err := service.InstallImmediateBillingRefundDrain()
	if err != nil {
		return nil, err
	}
	app := newApplicationRuntime()
	app.refundDrain = owner
	return app, nil
}

// drainStartupWorkers covers producers that can start before app.Start. A
// hook ignoring cancellation remains owned; do not close shared pools on a
// deadline. A preinstalled refund owner must join only after those producers,
// within the same budget. A failed scoped observation never permits closing
// shared pools. No normal worker or flush starts on failed startup.
func (app *applicationRuntime) drainStartupWorkers() bool {
	observation := app.writerObservation
	if observation != nil {
		observation.invalidate()
	}
	app.workers.BeginDrain()
	app.workers.ForceCancel()
	if app.pluginRefresh != nil {
		app.pluginRefresh.BeginDrain()
		app.pluginRefresh.ForceCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := app.workers.Wait(ctx)
	if app.pluginRefresh != nil {
		err = errors.Join(err, app.pluginRefresh.Wait(ctx))
	}
	if observation != nil {
		// Startup may fail before the full producer/flush prerequisites exist.
		// Do not run normal finalization or seal individual owners piecemeal.
		// Keep the installed group intact and let the isolated caller discard
		// the process without explicit shared-resource closure.
		common.SysError("scoped writer startup failed; shared pools will not be explicitly closed")
		return false
	}
	owner := app.refundDrain
	if err == nil {
		if stopErr := app.drainAdditionalBilling(ctx); stopErr != nil {
			common.SysError("startup billing drain incomplete; pools remain open")
			return false
		}
	}
	if owner == nil {
		return !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
	}
	// Do not seal refund admission while an owned producer may still submit.
	if err != nil || runtimeFinalizationBudgetError(ctx) != nil {
		return false
	}
	done := make(chan error, 1)
	go func() {
		if err := runtimeFinalizationBudgetError(ctx); err != nil {
			done <- err
			return
		}
		done <- owner.Drain(ctx)
	}()
	err, inBudget := awaitRuntimeFinalization(ctx, done)
	if !inBudget || err != nil {
		common.SysError("startup refund drain incomplete; shared pools will not be explicitly closed")
		return false
	}
	return true
}

// Start runs after HTTP bind and all module/task registration. No lease can be
// claimed before the adaptor factory and handlers have been installed.
func (app *applicationRuntime) Start(balanceInterval time.Duration, enablePprof bool) {
	policy, _ := parseServingProcessPolicy("combined", common.IsMasterNode)
	app.StartProcess(policy, balanceInterval, enablePprof)
}

func (app *applicationRuntime) StartProcess(policy servingProcessPolicy, balanceInterval time.Duration, enablePprof bool) {
	if app.writerObservation == nil {
		model.StartProcessRuntimeWorkers(app.workers, common.SyncFrequency, policy.sharedWorkers())
	} else if err := model.StartRuntimeWorkersWithBatchObservation(app.workers, common.SyncFrequency, app.writerObservation.batch); err != nil {
		app.writerObservation.invalidate()
		return
	}
	if policy.sharedWorkers() {
		startExtensionRuntimeWorkers(app.workers)
		if common.BillingHotSwitchEnabled() {
			app.workers.Go("billing-mode-handover", func(schedule, work context.Context) {
				lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, false, func(ctx context.Context) {
					if err := model.AdvanceBillingModeAccounts(ctx, 128); err != nil {
						common.SysError("billing mode handover deferred: " + common.MaskSensitiveLogInfo(err.Error()))
					}
				})
			})
		}
	}
	controller.StartProcessRuntimeWorkers(app.workers, balanceInterval, !policy.standalone())
	service.StartProcessRuntimeWorkers(app.workers, policy.sharedWorkers(), policy.masterWorkers())
	service.StartFundedLaneRuntimeWorkers(app.workers)
	app.workers.Go("websocket-invalidation", func(schedule, _ context.Context) { wsmanager.RunSubscriber(schedule) })
	app.workers.Go("system-monitor", common.RunSystemMonitor)
	app.workers.Go("gc-heap-floor", common.RunGCHeapFloor)
	app.workers.Go("performance-flush", perfmetrics.RunFlush)
	app.workers.Go("token-routing-metric-flush", service.RunTokenRoutingMetricFlush)
	if common.SyncFrequency > 0 {
		app.workers.Go("authorization-policy-sync", func(schedule, work context.Context) {
			lifecycle.Periodic(schedule, work, func() time.Duration { return time.Duration(common.SyncFrequency) * time.Second }, false, func(context.Context) {
				if err := authz.ReloadPolicy(); err != nil {
					common.SysError("authorization policy refresh failed: " + common.MaskSensitiveLogInfo(err.Error()))
				}
			})
		})
	}
	if enablePprof {
		if mutexFraction := common.GetEnvOrDefault("GO_MUTEX_PROFILE_FRACTION", 0); mutexFraction != 0 {
			runtime.SetMutexProfileFraction(mutexFraction)
		}
		if blockRate := common.GetEnvOrDefault("GO_BLOCK_PROFILE_RATE", 0); blockRate != 0 {
			runtime.SetBlockProfileRate(blockRate)
		}
		app.workers.Go("cpu-profile-monitor", common.RunCPUProfileMonitor)
		listener, err := net.Listen("tcp", "127.0.0.1:8005")
		if err != nil {
			common.SysError("failed to bind pprof listener: " + err.Error())
			return
		}
		app.profileServer = &http.Server{Handler: http.DefaultServeMux, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second}
		app.workers.Go("pprof-http", func(schedule, _ context.Context) {
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				<-schedule.Done()
				_ = app.profileServer.Close()
			}()
			if err := app.profileServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				common.SysError("pprof server stopped: " + err.Error())
			}
			<-stopped
		})
	}
}

// Shutdown reports whether registered work joined and finalization succeeded
// within the hard bounds. It does not prove untracked legacy writers stopped.
// If false, the caller must not explicitly close shared pools under live work.
func (app *applicationRuntime) Shutdown(server *http.Server) bool {
	if common.BillingHotSwitchEnabled() {
		model.SetBillingModeRuntimeReady(false, "process_draining")
	}
	if app.writerObservation != nil && !app.writerObservation.beginShutdown() {
		return false
	}
	app.gate.BeginDrain()
	app.workers.BeginDrain()
	socketsClosed := make(chan struct{})
	go func() { defer close(socketsClosed); wsmanager.Shutdown() }()

	timeout := common.GetEnvOrDefault("SHUTDOWN_TIMEOUT_SECONDS", 120)
	if timeout <= 0 || timeout > 3600 {
		timeout = 120
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	if err := server.Shutdown(ctx); err != nil {
		common.SysError("HTTP graceful shutdown deadline reached")
	}
	requestsErr := app.gate.Wait(ctx)
	workersErr := app.workers.Wait(ctx)
	joined := requestsErr == nil && !errors.Is(workersErr, context.DeadlineExceeded) && !errors.Is(workersErr, context.Canceled)
	select {
	case <-socketsClosed:
	case <-ctx.Done():
		joined = false
	}
	cancel()
	if app.writerObservation != nil && workersErr != nil {
		app.writerObservation.invalidate()
	}
	if workersErr != nil {
		common.SysError("runtime worker shutdown: " + workersErr.Error())
	}
	if !joined {
		app.workers.ForceCancel()
		if app.pluginRefresh != nil {
			app.pluginRefresh.ForceCancel()
		}
		_ = server.Close()
		forced, stop := context.WithTimeout(context.Background(), 10*time.Second)
		requestsErr = app.gate.Wait(forced)
		workersErr = app.workers.Wait(forced)
		if app.writerObservation != nil && workersErr != nil {
			app.writerObservation.invalidate()
		}
		joined = requestsErr == nil && !errors.Is(workersErr, context.DeadlineExceeded) && !errors.Is(workersErr, context.Canceled)
		select {
		case <-socketsClosed:
		case <-forced.Done():
			joined = false
		}
		stop()
		if !joined {
			common.SysError("runtime drain incomplete; shared pools will not be closed under active work")
			return false
		}
	}

	// Client/root cancellation must not preempt the final metric flush.
	// Local refund/cache owners are sealed only after joined producers. The
	// production constructor owns both durable and legacy refund callbacks.
	cleanup, finish := context.WithTimeout(context.Background(), 30*time.Second)
	defer finish()
	// Accepted HTTP/scheduled producers may need their first shared refresh
	// while quiescing. Close this nested admission only after they all join.
	// A canceled waiter is not evidence that its shared leader stopped.
	if app.pluginRefresh != nil {
		app.pluginRefresh.BeginDrain()
		if err := app.pluginRefresh.Wait(cleanup); err != nil {
			app.pluginRefresh.ForceCancel()
			common.SysError("plugin refresh drain incomplete; shared pools remain open")
			return false
		}
	}
	done := make(chan error, 1)
	go func() {
		if app.writerObservation != nil {
			done <- app.writerObservation.finishWithAdditionalBilling(cleanup, app.drainAdditionalBilling)
			return
		}
		if app.refundDrain != nil {
			if err := app.refundDrain.Drain(cleanup); err != nil {
				done <- err
				return
			}
		}
		if err := app.drainAdditionalBilling(cleanup); err != nil {
			done <- err
			return
		}
		if err := service.DrainTokenRoutingMetrics(cleanup); err != nil {
			done <- err
			return
		}
		if err := perfmetrics.Drain(cleanup); err != nil {
			done <- err
			return
		}
		done <- errors.Join(model.FlushRuntimeData(cleanup), common.StopPyroScope())
	}()
	err, inBudget := awaitRuntimeFinalization(cleanup, done)
	if !inBudget {
		if app.writerObservation != nil {
			app.writerObservation.invalidate()
		}
		common.SysError("runtime finalization exceeded deadline; shared pools will not be explicitly closed")
		return false
	}
	if err != nil {
		common.SysError("runtime finalization failed: " + common.MaskSensitiveLogInfo(err.Error()))
		return false
	}
	// Local completion never grants permission to close shared pools for an
	// isolated writer observation. Ordinary success is not a writer fence.
	return app.writerObservation == nil
}

// All HTTP and scheduled producers have joined before accepted batches drain
// and the independently owned lane pools close. A timeout keeps shared pools
// open; it does not pretend unfinished SQL or original owner intents vanished.
func (app *applicationRuntime) drainAdditionalBilling(ctx context.Context) error {
	if app.speedBillingStop != nil {
		if err := app.speedBillingStop(ctx); err != nil {
			return err
		}
	}
	if app.speedLogStop != nil {
		if err := app.speedLogStop(ctx); err != nil {
			return err
		}
	}
	if app.billingBatchStop != nil {
		if err := app.billingBatchStop(ctx); err != nil {
			return err
		}
	}
	if app.fundedLaneStop != nil {
		return app.fundedLaneStop(ctx)
	}
	return nil
}

// A completion that becomes observable after the finalization deadline must
// not authorize closing the pools. select does not prioritize a ready
// deadline over a ready result, and the cancellation signal can lag its timer.
func awaitRuntimeFinalization(ctx context.Context, done <-chan error) (error, bool) {
	select {
	case <-ctx.Done():
		return ctx.Err(), false
	case err := <-done:
		if ctxErr := runtimeFinalizationBudgetError(ctx); ctxErr != nil {
			return ctxErr, false
		}
		return err, true
	}
}

func runtimeFinalizationBudgetError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
