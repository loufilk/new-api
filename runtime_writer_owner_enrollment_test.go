package main

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

const scopedWriterEnrollmentFixture = "NEWAPI_SCOPED_WRITER_ENROLLMENT_FIXTURE"

// A subprocess keeps one-way globals private to each source regression. This
// only constructs the isolated observation; there are no producers, service
// starts, listener, database, or environment credentials in the fixture.
func TestScopedWriterOwnerEnrollmentPublishesAllOrNothing(t *testing.T) {
	if scenario := os.Getenv(scopedWriterEnrollmentFixture); scenario != "" {
		testScopedWriterOwnerEnrollment(t, scenario)
		return
	}
	bin, err := os.Executable()
	require.NoError(t, err)
	for _, scenario := range []string{"all", "hydration-conflict", "immediate-conflict", "legacy-conflict"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "-test.run=^TestScopedWriterOwnerEnrollmentPublishesAllOrNothing$", "-test.timeout=20s")
			cmd.Env = []string{scopedWriterEnrollmentFixture + "=" + scenario}
			output, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", output)
		})
	}
}

func testScopedWriterOwnerEnrollment(t *testing.T, scenario string) {
	join := func(context.Context) error { return nil }
	var err error
	switch scenario {
	case "all":
		app, err := newApplicationRuntimeWithScopedWriterObservation(1, join)
		require.NoError(t, err)
		require.NotNil(t, app.writerObservation)
		_, err = model.InstallUserAuthCacheHydrationDrain()
		require.Error(t, err)
		_, err = service.InstallImmediateBillingRefundDrain()
		require.Error(t, err)
		_, err = service.InstallLegacyRefundDrain()
		require.Error(t, err)
		_, err = newApplicationRuntimeWithScopedWriterObservation(1, join)
		require.ErrorContains(t, err, "cannot reuse this process")
		return
	case "hydration-conflict":
		_, err = model.InstallUserAuthCacheHydrationDrain()
	case "immediate-conflict":
		_, err = service.InstallImmediateBillingRefundDrain()
	case "legacy-conflict":
		_, err = service.InstallLegacyRefundDrain()
	default:
		t.Fatalf("unknown scoped writer enrollment fixture")
	}
	require.NoError(t, err)
	app, err := newApplicationRuntimeWithScopedWriterObservation(1, join)
	require.Nil(t, app)
	require.ErrorContains(t, err, "discard process")
	// Check that failed composition left the other slots available without
	// overwriting the original single owner. The fixture then exits.
	_, hydrationErr := model.InstallUserAuthCacheHydrationDrain()
	_, immediateErr := service.InstallImmediateBillingRefundDrain()
	_, legacyErr := service.InstallLegacyRefundDrain()
	require.Equal(t, scenario == "hydration-conflict", hydrationErr != nil, "hydration")
	require.Equal(t, scenario == "immediate-conflict", immediateErr != nil, "immediate")
	require.Equal(t, scenario == "legacy-conflict", legacyErr != nil, "legacy")
	app, err = newApplicationRuntimeWithScopedWriterObservation(1, join)
	require.Nil(t, app)
	require.ErrorContains(t, err, "cannot reuse this process")
}
