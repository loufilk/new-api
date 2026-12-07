package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// These source regressions inject only pure callbacks; they do not mutate the
// process-global service policy, read operator environment or start resources.
func TestScopedTextReservationStartupCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, arm, targets string
		serving            bool
	}{
		{"unset ignores stale scope", "", "invalid-private-scope", true},
		{"off ignores stale scope", "off", "901:chat", true},
		{"migration ignores everything", "secret-invalid-arm", "invalid-private-scope", false},
		{"CLI remains exempt", scopedTextReservationLaunchV1, "901:chat", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			p, err := prepareScopedTextReservationStartupWith(tc.serving, tc.arm, tc.targets,
				func(string) error { calls++; return nil }, func() { calls++ })
			if err != nil {
				t.Fatal(err)
			}
			after, err := p.bindBeforeResources()
			if err != nil || after != nil || calls != 0 {
				t.Fatal("disabled or exempt path changed state")
			}
			if p.String() != "scoped text output reservation launch=off" {
				t.Fatal("invalid off description")
			}
		})
	}
}

func TestScopedTextReservationStartupRejectsWithoutSideEffects(t *testing.T) {
	for _, tc := range []struct{ arm, targets string }{
		{"true", "901:chat"}, {" scoped-text-v1", "901:chat"}, {"scoped-text-v1 ", "901:chat"},
		{scopedTextReservationLaunchV1, ""}, {scopedTextReservationLaunchV1, "901:chat,901:chat"},
		{scopedTextReservationLaunchV1, "*:chat"}, {scopedTextReservationLaunchV1, "901:gemini"},
		{scopedTextReservationLaunchV1, "0:chat"}, {scopedTextReservationLaunchV1, "0901:chat"},
		{scopedTextReservationLaunchV1, "901:chat,"}, {scopedTextReservationLaunchV1, strings.Repeat("private-marker", 1000)},
	} {
		calls := 0
		p, err := prepareScopedTextReservationStartupWith(true, tc.arm, tc.targets,
			func(string) error { calls++; return nil }, func() { calls++ })
		if err == nil || calls != 0 || p.configure != nil {
			t.Fatal("invalid policy must not configure")
		}
		if strings.Contains(err.Error(), "901") || strings.Contains(err.Error(), "private-marker") {
			t.Fatal("error leaked raw policy")
		}
	}
}

func TestScopedTextReservationStartupOrderingAndRedaction(t *testing.T) {
	const raw = "901:chat,901:responses,902:claude"
	events := []string{}
	p, err := prepareScopedTextReservationStartupWith(true, scopedTextReservationLaunchV1, raw,
		func(got string) error {
			if got != raw {
				t.Fatal("scope was not preserved exactly")
			}
			events = append(events, "configured")
			return nil
		}, func() { events = append(events, "options-loaded") })
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatal("parse must be pure")
	}
	if got := fmt.Sprintf("%+v", p); strings.Contains(got, "901") || strings.Contains(got, "902") || !strings.Contains(got, "validated_pairs=3") {
		t.Fatal("description must disclose only aggregate metadata")
	}
	after, err := p.bindBeforeResources()
	if err != nil || after == nil || strings.Join(events, ",") != "configured" {
		t.Fatal("invalid pre-resource bind")
	}
	after()
	if strings.Join(events, ",") != "configured,options-loaded" {
		t.Fatal("option reconciliation out of order")
	}
}

func TestScopedTextReservationStartupFailedBindHasNoOptionCallback(t *testing.T) {
	calls := 0
	p, err := prepareScopedTextReservationStartupWith(true, scopedTextReservationLaunchV1, "901:chat",
		func(string) error { return errors.New("private-marker-901") }, func() { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	after, err := p.bindBeforeResources()
	if err == nil || after != nil || calls != 0 || strings.Contains(err.Error(), "901") || strings.Contains(err.Error(), "private-marker") {
		t.Fatal("unsafe error or post-option callback")
	}
	for _, tc := range []struct {
		config func(string) error
		loaded func()
	}{
		{nil, func() {}}, {func(string) error { return nil }, nil},
	} {
		if _, err := prepareScopedTextReservationStartupWith(true, scopedTextReservationLaunchV1, "901:chat", tc.config, tc.loaded); err == nil {
			t.Fatal("missing dependency accepted")
		}
	}
}
