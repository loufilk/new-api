package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServingRuntimeOwnsRefundAndHydrationDrains(t *testing.T) {
	const child = "NEWAPI_REVIEW_SERVING_DRAINS_CHILD"
	if os.Getenv(child) == "yes" {
		common.BatchUpdateEnabled, common.DataExportEnabled = false, false
		app, err := newServingApplicationRuntime()
		require.NoError(t, err)
		require.NotNil(t, app.refundDrain)
		_, err = service.InstallImmediateBillingRefundDrain()
		require.Error(t, err)
		_, err = service.InstallLegacyRefundDrain()
		require.Error(t, err)
		_, err = model.InstallUserAuthCacheHydrationDrain()
		require.Error(t, err)
		require.True(t, app.Shutdown(&http.Server{}))
		return
	}
	bin, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestServingRuntimeOwnsRefundAndHydrationDrains$", "-test.timeout=20s")
	cmd.Env = []string{child + "=yes"}
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
}

func TestServingLocalDrainsPreserveProducerOrderAndFailures(t *testing.T) {
	for _, failure := range []string{"", "legacy", "immediate", "hydration"} {
		t.Run("failure="+failure, func(t *testing.T) {
			var order []string
			stage := func(name string) func(context.Context) error {
				return func(context.Context) error {
					order = append(order, name)
					if failure == name {
						return errors.New("synthetic uncertain writer")
					}
					return nil
				}
			}
			drains := runtimeLocalDrains{legacy: stage("legacy"), immediate: stage("immediate"), hydration: stage("hydration")}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := drains.Drain(ctx)
			if failure == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "synthetic uncertain writer")
			}
			want := []string{"legacy", "immediate", "hydration"}
			if failure == "legacy" {
				want = want[:1]
			} else if failure == "immediate" {
				want = want[:2]
			}
			assert.Equal(t, want, order, "seal cache hydration only after refund producers finish")
		})
	}
}
