package model

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestGroupConfigNotificationUsesPrimaryRevision(t *testing.T) {
	mapping := []GroupRenameMapping{{From: "before", To: "after"}}
	for _, tc := range []struct {
		name      string
		event     int64
		primary   int64
		wantScope []GroupRenameMapping
	}{
		{"matching wake", 2, 2, mapping},
		{"delayed wake", 2, 3, nil},
		{"future wake", 5, 2, nil},
		{"no committed generation", 2, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			reads, applies := 0, 0
			err := reconcileGroupConfigNotification(ctx, groupConfigInvalidationEvent{Version: tc.event, Mappings: mapping},
				func(got context.Context) (int64, error) {
					reads++
					if got != ctx {
						t.Fatal("primary lookup did not retain subscriber lifecycle")
					}
					return tc.primary, nil
				},
				func(version int64, scope []GroupRenameMapping, reloadOptions bool) error {
					applies++
					if version != tc.primary || !slices.Equal(scope, tc.wantScope) || !reloadOptions {
						t.Fatalf("unexpected revision/scope/reload: %d, %v, %t", version, scope, reloadOptions)
					}
					return nil
				})
			if err != nil || reads != 1 || applies != 1 {
				t.Fatalf("expected exactly one read and apply, got %d, %d, %v", reads, applies, err)
			}
		})
	}
}

func TestGroupConfigNotificationNeverAppliesUnconfirmedPrimary(t *testing.T) {
	for _, kind := range []string{"read failure", "canceled during primary read", "invalid event"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			readFailure := errors.New("isolated primary read failure")
			wantErr := readFailure
			event := groupConfigInvalidationEvent{Version: 2}
			if kind == "invalid event" {
				event.Version, wantErr = -1, ErrGroupConfigChanged
			} else if kind == "canceled during primary read" {
				wantErr = context.Canceled
			}
			err := reconcileGroupConfigNotification(ctx, event,
				func(context.Context) (int64, error) {
					if kind == "invalid event" {
						t.Fatal("invalid notification reached primary reader")
					}
					if kind == "canceled during primary read" {
						cancel()
						return 2, nil
					}
					return 0, readFailure
				},
				func(int64, []GroupRenameMapping, bool) error {
					t.Fatal("unconfirmed revision reached cache application")
					return nil
				})
			if !errors.Is(err, wantErr) {
				t.Fatalf("expected %v, got %v", wantErr, err)
			}
		})
	}
}

func TestGroupConfigRefreshRepairsEveryMissedOrPartialRevision(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		version, current     int64
		initialized, invalid bool
		mappings             int
		targeted             bool
	}{
		{"known contiguous revision", 2, 1, true, false, 1, true},
		{"observed initial zero", 1, 0, true, false, 1, true},
		{"missed one wake", 3, 1, true, false, 1, false},
		{"uninitialized node", 2, 1, false, false, 1, false},
		{"previous refresh incomplete", 2, 1, true, true, 1, false},
		{"no authoritative mapping for revision", 2, 1, true, false, 0, false},
		{"retry same dirty revision", 2, 2, true, true, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := canApplyTargetedGroupRefresh(tc.version, tc.current, tc.initialized, tc.invalid, tc.mappings); got != tc.targeted {
				t.Fatalf("targeted cache refresh = %t, want %t", got, tc.targeted)
			}
		})
	}
}

func TestGroupConfigNotificationPropagatesCacheOnlyRefreshFailure(t *testing.T) {
	wantErr := errors.New("subscription cache is unavailable")
	err := reconcileGroupConfigNotification(t.Context(), groupConfigInvalidationEvent{Version: 5},
		func(context.Context) (int64, error) { return 5, nil },
		func(int64, []GroupRenameMapping, bool) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("incomplete cache refresh returned %v, want %v", err, wantErr)
	}
}

func TestGroupConfigDirtyRecoveryDoesNotAcknowledgeFailedPlanRefresh(t *testing.T) {
	previousVersion := groupConfigAppliedVersion.Load()
	previousInitialized := groupConfigVersionInitialized.Load()
	previousInvalid := groupConfigRuntimeInvalid.Load()
	t.Cleanup(func() {
		groupConfigAppliedVersion.Store(previousVersion)
		groupConfigVersionInitialized.Store(previousInitialized)
		groupConfigRuntimeInvalid.Store(previousInvalid)
	})
	groupConfigAppliedVersion.Store(4)
	groupConfigVersionInitialized.Store(true)
	groupConfigRuntimeInvalid.Store(false)
	wantErr := errors.New("synthetic plan cache purge failure")
	failRefresh := func(_ []GroupRenameMapping, full, notify bool) error {
		if !full || notify {
			t.Fatalf("expected full cache-only refresh, full=%t notify=%t", full, notify)
		}
		return wantErr
	}
	// The real subscriber apply path detects a missed revision and leaves the
	// runtime invalid when purging cached plans fails.
	mapping := []GroupRenameMapping{{From: "before", To: "after"}}
	err := applyGroupConfigInvalidationWithRefresh(6, mapping, true, false, func() error { return nil }, failRefresh)
	if !errors.Is(err, wantErr) || !groupConfigRuntimeInvalid.Load() || groupConfigAppliedVersion.Load() != 4 {
		t.Fatalf("failed notification advanced the revision: %v", err)
	}
	// The request fence retries the same version through this branch. It must
	// re-read options, but a successful reload never substitutes for purge.
	reloaded := 0
	err = applyGroupConfigInvalidationWithRefresh(6, nil, true, false, func() error {
		reloaded++
		return nil
	}, failRefresh)
	if !errors.Is(err, wantErr) || !groupConfigRuntimeInvalid.Load() || groupConfigAppliedVersion.Load() != 4 || reloaded != 1 {
		t.Fatalf("failed request repair advanced the revision or skipped options: %v, reloads=%d", err, reloaded)
	}
	// Mirrors the periodic fallback, which already owns the cache/policy locks.
	// It must not claim the revision just because its options read succeeded.
	requestPolicyOptionMutex.Lock()
	groupConfigRuntimeMutex.Lock()
	t.Cleanup(requestPolicyOptionMutex.Unlock)
	t.Cleanup(groupConfigRuntimeMutex.Unlock)
	err = applyGroupConfigInvalidationWithRefresh(6, nil, false, false, func() error {
		t.Fatal("periodic fallback reloaded options a second time")
		return nil
	}, failRefresh)
	if !errors.Is(err, wantErr) || !groupConfigRuntimeInvalid.Load() || groupConfigAppliedVersion.Load() != 4 {
		t.Fatalf("failed periodic repair advanced the revision: %v", err)
	}
	err = applyGroupConfigInvalidationWithRefresh(6, nil, false, false, nil, func(_ []GroupRenameMapping, full, notify bool) error {
		if !full || notify {
			t.Fatalf("expected full successful cache-only repair, full=%t notify=%t", full, notify)
		}
		return nil
	})
	if err != nil || groupConfigRuntimeInvalid.Load() || groupConfigAppliedVersion.Load() != 6 {
		t.Fatalf("successful repair did not advance the revision: %v", err)
	}
}
