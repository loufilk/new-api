package main

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScopedWriterObservationJoinsAdditionalBillingBeforeFlush(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "joined"
		if fail {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			var calls []string
			app := newApplicationRuntime()
			app.writerObservation = observationFixture(&calls, "")
			app.billingBatchStop = func(context.Context) error {
				calls = append(calls, "settlement-batch")
				if fail {
					return errors.New("settlement worker did not join")
				}
				return nil
			}
			app.fundedLaneStop = func(context.Context) error {
				calls = append(calls, "funded-pools")
				return nil
			}
			require.False(t, app.Shutdown(&http.Server{}))
			want := []string{"additional", "legacy+cache", "immediate", "hydration", "settlement-batch"}
			if !fail {
				want = append(want, "funded-pools", "metrics", "batch", "profiler")
			}
			require.Equal(t, want, calls)
			require.Equal(t, !fail, app.writerObservation.localCompletion())
		})
	}
}
