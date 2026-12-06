package service

import (
	"testing"

	"github.com/QuantumNous/new-api/internal/localwriterowners"
	"github.com/stretchr/testify/require"
)

// Local registry fixtures do not alter the process-global enrollment or start
// producers. The public installers delegate to the same registry methods.
func TestPairedBillingRefundOwnerEnrollmentIsPermanent(t *testing.T) {
	registry := billingRefundOwnerRegistry{registry: &localwriterowners.Registry{}}
	require.Nil(t, registry.immediateOwner())
	require.Nil(t, registry.legacyOwner())
	immediate, legacy, err := registry.installPair()
	require.NoError(t, err)
	require.NotNil(t, immediate.tracker)
	require.Same(t, immediate, registry.immediateOwner())
	require.Same(t, legacy, registry.legacyOwner())

	secondImmediate, secondLegacy, err := registry.installPair()
	require.ErrorIs(t, err, errPairedBillingRefundDrainsInstalled)
	require.Nil(t, secondImmediate)
	require.Nil(t, secondLegacy)
	secondImmediate, err = registry.installImmediate()
	require.ErrorIs(t, err, errImmediateBillingRefundDrainInstalled)
	require.Nil(t, secondImmediate)
	secondLegacy, err = registry.installLegacy()
	require.ErrorIs(t, err, errLegacyRefundDrainOwner)
	require.Nil(t, secondLegacy)
	require.Same(t, immediate, registry.immediateOwner())
	require.Same(t, legacy, registry.legacyOwner())
}

func TestPairedBillingRefundOwnerConflictDoesNotFillAnEmptySlot(t *testing.T) {
	for _, initial := range []string{"immediate", "legacy"} {
		t.Run(initial, func(t *testing.T) {
			registry := billingRefundOwnerRegistry{registry: &localwriterowners.Registry{}}
			if initial == "immediate" {
				_, err := registry.installImmediate()
				require.NoError(t, err)
			} else {
				_, err := registry.installLegacy()
				require.NoError(t, err)
			}
			priorImmediate, priorLegacy := registry.immediateOwner(), registry.legacyOwner()
			immediate, legacy, err := registry.installPair()
			require.ErrorIs(t, err, errPairedBillingRefundDrainsInstalled)
			require.Nil(t, immediate)
			require.Nil(t, legacy)
			require.True(t, priorImmediate == registry.immediateOwner())
			require.True(t, priorLegacy == registry.legacyOwner())

			// The pre-existing isolated single-owner constructors still allow
			// a deliberate companion enrollment and preserve original identity.
			if initial == "immediate" {
				require.Nil(t, registry.legacyOwner())
				companion, err := registry.installLegacy()
				require.NoError(t, err)
				require.Same(t, priorImmediate, registry.immediateOwner())
				require.Same(t, companion, registry.legacyOwner())
			} else {
				require.Nil(t, registry.immediateOwner())
				companion, err := registry.installImmediate()
				require.NoError(t, err)
				require.Same(t, priorLegacy, registry.legacyOwner())
				require.Same(t, companion, registry.immediateOwner())
			}
		})
	}
}

func TestPairedBillingRefundOwnerEnrollmentRaces(t *testing.T) {
	for _, initial := range []string{"immediate", "legacy", "pair"} {
		t.Run(initial, func(t *testing.T) {
			registry := billingRefundOwnerRegistry{registry: &localwriterowners.Registry{}}
			type result struct {
				immediate *ImmediateBillingRefundDrain
				legacy    *LegacyRefundDrain
				err       error
			}
			start := make(chan struct{})
			pairResult, competitor := make(chan result, 1), make(chan result, 1)
			go func() {
				<-start
				i, l, err := registry.installPair()
				pairResult <- result{i, l, err}
			}()
			go func() {
				<-start
				switch initial {
				case "immediate":
					i, err := registry.installImmediate()
					competitor <- result{immediate: i, err: err}
				case "legacy":
					l, err := registry.installLegacy()
					competitor <- result{legacy: l, err: err}
				case "pair":
					i, l, err := registry.installPair()
					competitor <- result{i, l, err}
				}
			}()
			close(start)
			pair, other := <-pairResult, <-competitor
			if pair.err == nil {
				want := map[string]error{
					"immediate": errImmediateBillingRefundDrainInstalled,
					"legacy":    errLegacyRefundDrainOwner,
					"pair":      errPairedBillingRefundDrainsInstalled,
				}[initial]
				require.ErrorIs(t, other.err, want)
				require.Nil(t, other.immediate)
				require.Nil(t, other.legacy)
				require.Same(t, pair.immediate, registry.immediateOwner())
				require.Same(t, pair.legacy, registry.legacyOwner())
			} else {
				require.ErrorIs(t, pair.err, errPairedBillingRefundDrainsInstalled)
				require.Nil(t, pair.immediate)
				require.Nil(t, pair.legacy)
				require.NoError(t, other.err)
				require.True(t, registry.immediateOwner() == other.immediate)
				require.True(t, registry.legacyOwner() == other.legacy)
			}
		})
	}
}

func TestIndependentBillingRefundOwnerEnrollmentsDoNotLoseCompanions(t *testing.T) {
	registry := billingRefundOwnerRegistry{registry: &localwriterowners.Registry{}}
	start := make(chan struct{})
	immediate := make(chan *ImmediateBillingRefundDrain, 1)
	legacy := make(chan *LegacyRefundDrain, 1)
	go func() {
		<-start
		i, _ := registry.installImmediate()
		immediate <- i
	}()
	go func() {
		<-start
		l, _ := registry.installLegacy()
		legacy <- l
	}()
	close(start)
	i, l := <-immediate, <-legacy
	require.NotNil(t, i)
	require.NotNil(t, l)
	require.Same(t, i, registry.immediateOwner())
	require.Same(t, l, registry.legacyOwner())
}
