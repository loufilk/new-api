package localwriterowners

import (
	"errors"
	"testing"
)

func TestOwnerRegistryPublishesWholeSnapshot(t *testing.T) {
	var registry Registry
	immediate := NewSlot[int](ImmediateRefund)
	legacy := NewSlot[string](LegacyRefund)
	hydration := NewSlot[bool](AuthCacheHydration)
	i, l, h := 1, "legacy", true
	bindings := []Binding{immediate.Prepare(&i), legacy.Prepare(&l), hydration.Prepare(&h)}
	if registry.active.Load() != nil || immediate.Load(&registry) != nil || legacy.Load(&registry) != nil || hydration.Load(&registry) != nil {
		t.Fatal("preparing owners changed the registry")
	}
	if err := registry.Publish(bindings...); err != nil {
		t.Fatal(err)
	}
	snapshot := registry.active.Load()
	if snapshot == nil || snapshot[ImmediateRefund].identity == nil || snapshot[LegacyRefund].identity == nil || snapshot[AuthCacheHydration].identity == nil {
		t.Fatal("published snapshot does not contain all three owners")
	}
	if immediate.Load(&registry) != &i || legacy.Load(&registry) != &l || hydration.Load(&registry) != &h {
		t.Fatal("owner identity changed")
	}
	if err := registry.Publish(bindings...); !errors.Is(err, errOccupiedSlot) || registry.active.Load() != snapshot {
		t.Fatal("repeat publication replaced a permanent owner")
	}
	foreignImmediate := NewSlot[string](ImmediateRefund)
	if foreignImmediate.Load(&registry) != nil {
		t.Fatal("different slot identity accessed an installed owner")
	}
}

func TestOwnerRegistryInvalidOrConflictingBindingsNeverPublishPartially(t *testing.T) {
	immediate := NewSlot[int](ImmediateRefund)
	legacy := NewSlot[string](LegacyRefund)
	hydration := NewSlot[bool](AuthCacheHydration)
	i, l, h := 1, "prior", true
	newLegacy := "must not replace"
	var empty Registry
	invalid := [][]Binding{
		nil,
		{immediate.Prepare(&i), hydration.Prepare(nil)},
		{immediate.Prepare(&i), immediate.Prepare(&i)},
		{immediate.Prepare(&i), NewSlot[int](255).Prepare(&i)},
	}
	for _, bad := range invalid {
		if err := empty.Publish(bad...); !errors.Is(err, errInvalidBindings) || empty.active.Load() != nil {
			t.Fatal("invalid enrollment modified the registry")
		}
	}
	var registry Registry
	if err := registry.Publish(legacy.Prepare(&l)); err != nil {
		t.Fatal(err)
	}
	prior := registry.active.Load()
	// Test the conflict both after and before the fresh slot is visited.
	for _, bindings := range [][]Binding{
		{immediate.Prepare(&i), legacy.Prepare(&newLegacy), hydration.Prepare(&h)},
		{legacy.Prepare(&newLegacy), immediate.Prepare(&i), hydration.Prepare(&h)},
	} {
		if err := registry.Publish(bindings...); !errors.Is(err, errOccupiedSlot) || registry.active.Load() != prior {
			t.Fatal("an occupied slot partially published other bindings")
		}
		if legacy.Load(&registry) != &l || immediate.Load(&registry) != nil || hydration.Load(&registry) != nil {
			t.Fatal("conflict did not preserve exact prior owners")
		}
	}
}

func TestOwnerRegistryConcurrentTripleAndSinglePublication(t *testing.T) {
	immediate := NewSlot[int](ImmediateRefund)
	legacy := NewSlot[string](LegacyRefund)
	hydration := NewSlot[bool](AuthCacheHydration)
	i, l, h, preexistingH := 1, "legacy", true, false
	var registry Registry
	start := make(chan struct{})
	triple, single := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		triple <- registry.Publish(immediate.Prepare(&i), legacy.Prepare(&l), hydration.Prepare(&h))
	}()
	go func() {
		<-start
		single <- registry.Publish(hydration.Prepare(&preexistingH))
	}()
	close(start)
	combinedErr, singleErr := <-triple, <-single
	switch {
	case combinedErr == nil && errors.Is(singleErr, errOccupiedSlot):
		if immediate.Load(&registry) != &i || legacy.Load(&registry) != &l || hydration.Load(&registry) != &h {
			t.Fatal("triple winner did not publish all three identities")
		}
	case singleErr == nil && errors.Is(combinedErr, errOccupiedSlot):
		if immediate.Load(&registry) != nil || legacy.Load(&registry) != nil || hydration.Load(&registry) != &preexistingH {
			t.Fatal("triple loser published a partial owner set")
		}
	default:
		t.Fatalf("unexpected enrollment results: triple=%v single=%v", combinedErr, singleErr)
	}
}
