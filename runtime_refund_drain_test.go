package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/internal/refunddrain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type runtimeRefundDrainFunc func(context.Context) error

func (fn runtimeRefundDrainFunc) Drain(ctx context.Context) error { return fn(ctx) }

// A private test process prevents real wsmanager.Shutdown from changing the
// other tests' process-global socket registry. No DB is opened: each fixture
// deliberately fails before metric flush or model.FlushRuntimeData. Inherited
// environment credentials/DSNs and service startup settings are not forwarded.
func TestShutdownImmediateRefundOwnership(t *testing.T) {
	if scenario := os.Getenv("NEWAPI_REFUND_DRAIN_FIXTURE"); scenario != "" {
		switch scenario {
		case "producers":
			testRefundDrainAfterProducers(t)
		case "timeout":
			testRefundDrainTimeout(t)
		case "constructor":
			assert.Nil(t, newApplicationRuntime().refundDrain)
			app, err := newApplicationRuntimeWithImmediateRefundDrain()
			require.NoError(t, err)
			require.NotNil(t, app.refundDrain)
			replacement, err := newApplicationRuntimeWithImmediateRefundDrain()
			require.Error(t, err)
			require.Nil(t, replacement, "the process-lifetime owner cannot be replaced")
		default:
			t.Fatal("unknown isolated refund drain fixture")
		}
		return
	}
	bin, err := os.Executable()
	require.NoError(t, err)
	for _, scenario := range []string{"producers", "timeout", "constructor"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "-test.run=^TestShutdownImmediateRefundOwnership$", "-test.timeout=20s")
			cmd.Env = []string{"NEWAPI_REFUND_DRAIN_FIXTURE=" + scenario}
			output, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", output)
		})
	}
}

func testRefundDrainAfterProducers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		owner := refunddrain.New()
		var queued []func()
		queue := func(fn func()) { queued = append(queued, fn) }
		drained := 0
		stopBeforeSQL := errors.New("synthetic stop before final flush")
		app.refundDrain = runtimeRefundDrainFunc(func(ctx context.Context) error {
			drained++
			owner.Seal()
			if err := owner.Wait(ctx); err != nil {
				return err
			}
			return stopBeforeSQL
		})
		entered, allowHandlerReturn := make(chan struct{}), make(chan struct{})
		handlerAccepted := make(chan bool, 1)
		handler := app.gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-allowHandlerReturn
			handlerAccepted <- owner.Submit(queue, func() {})
		}))
		go handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
		<-entered
		periodicAccepted := make(chan bool, 1)
		require.True(t, app.workers.Go("synthetic-refund-producer", func(schedule, work context.Context) {
			<-schedule.Done()
			periodicAccepted <- owner.Submit(queue, func() {})
		}))
		result := make(chan bool, 1)
		go func() { result <- app.Shutdown(&http.Server{}) }()
		synctest.Wait()
		require.Zero(t, drained, "handler must finish before refund admission is sealed")
		require.True(t, <-periodicAccepted)
		close(allowHandlerReturn)
		synctest.Wait()
		require.True(t, <-handlerAccepted)
		require.Equal(t, 1, drained)
		require.Len(t, queued, 2)
		select {
		case <-result:
			t.Fatal("shutdown returned while accepted refunds were still queued")
		default:
		}
		for _, fn := range queued {
			fn()
		}
		synctest.Wait()
		assert.False(t, <-result, "injected final failure must forbid shared-pool close")
		assert.False(t, app.Shutdown(&http.Server{}), "repeated shutdown must preserve failure")
		assert.Equal(t, 2, drained)
		require.False(t, owner.Submit(queue, func() {}))
	})
}

func testRefundDrainTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		owner := refunddrain.New()
		var queued func()
		calls := 0
		require.True(t, owner.Submit(func(fn func()) { queued = fn }, func() { calls++ }))
		app.refundDrain = runtimeRefundDrainFunc(func(ctx context.Context) error {
			owner.Seal()
			if err := owner.Wait(ctx); err != nil {
				return err
			}
			return errors.New("synthetic stop before final flush")
		})
		require.False(t, app.Shutdown(&http.Server{}), "timeout cannot authorize shared-pool close")
		assert.Zero(t, calls, "timeout must not cancel, replay or settle accepted work")
		queued()
		assert.Equal(t, 1, calls)
		require.False(t, app.Shutdown(&http.Server{}))
		assert.Equal(t, 1, calls)
	})
}
