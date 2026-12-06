package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func useNodeSyncContextRegistry(t *testing.T) {
	t.Helper()
	previous := nodeSync
	nodeSync = newNodeSyncRegistry()
	t.Cleanup(func() { nodeSync = previous })
}

func TestNodeSyncContextPreCancelledDoesNotReadOrReload(t *testing.T) {
	useNodeSyncContextRegistry(t)
	RegisterSyncTopic("alpha", func(context.Context) error { t.Fatal("unexpected reload"); return nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if syncNodeTopicsWithReader(ctx, func(context.Context, []string) (map[string]int64, error) {
		t.Fatal("unexpected revision read")
		return nil, nil
	}) {
		t.Fatal("cancellation must not report a sync")
	}
	if len(NodeSyncStates()) != 0 {
		t.Fatal("cancelled tick changed states")
	}
}

func TestNodeSyncContextReadBoundAndReloadLifetime(t *testing.T) {
	useNodeSyncContextRegistry(t)
	type marker struct{}
	ctx := context.WithValue(context.Background(), marker{}, "lifecycle")
	var readCtx context.Context
	RegisterSyncTopic("alpha", func(got context.Context) error {
		if got != ctx || got.Err() != nil {
			t.Fatal("reload must retain work context, not expired read context")
		}
		if _, ok := got.Deadline(); ok {
			t.Fatal("revision timeout leaked into reload")
		}
		return nil
	})
	before := time.Now()
	if !syncNodeTopicsWithReader(ctx, func(got context.Context, types []string) (map[string]int64, error) {
		readCtx = got
		deadline, ok := got.Deadline()
		if !ok || deadline.Before(before) || deadline.After(time.Now().Add(nodeSyncRevisionReadTimeout)) {
			t.Fatal("revision read lacks bounded deadline")
		}
		if got.Value(marker{}) != "lifecycle" || !reflect.DeepEqual(types, []string{"sync_alpha"}) {
			t.Fatal("read lost inherited context or task types")
		}
		return map[string]int64{"sync_alpha": 8}, nil
	}) {
		t.Fatal("completed reload was not reported")
	}
	if !errors.Is(readCtx.Err(), context.Canceled) || ctx.Err() != nil {
		t.Fatal("read context cleanup changed work context")
	}
	state := NodeSyncStates()["alpha"]
	if state.Revision != 8 || state.AppliedAt == 0 || state.Error != "" {
		t.Fatalf("unexpected applied state: %#v", state)
	}
}

func TestNodeSyncContextReadFailureRetainsRevisionThenRetries(t *testing.T) {
	useNodeSyncContextRegistry(t)
	old := NodeSyncTopicState{Revision: 4, AppliedAt: 10, Error: "earlier"}
	nodeSync.states["alpha"] = old
	calls := 0
	RegisterSyncTopic("alpha", func(context.Context) error { calls++; return nil })
	for _, readErr := range []error{errors.New("unavailable"), context.DeadlineExceeded} {
		if syncNodeTopicsWithReader(context.Background(), func(context.Context, []string) (map[string]int64, error) {
			return map[string]int64{"sync_alpha": 8}, readErr
		}) {
			t.Fatal("failed snapshot reported successful work")
		}
		if calls != 0 || !reflect.DeepEqual(NodeSyncStates()["alpha"], old) {
			t.Fatal("failed read changed applied revision")
		}
	}
	read := func(context.Context, []string) (map[string]int64, error) {
		return map[string]int64{"sync_alpha": 8}, nil
	}
	if !syncNodeTopicsWithReader(context.Background(), read) || calls != 1 {
		t.Fatal("successful retry failed to reload")
	}
	if syncNodeTopicsWithReader(context.Background(), read) || calls != 1 {
		t.Fatal("already applied revision reloaded")
	}
	if state := NodeSyncStates()["alpha"]; state.Revision != 8 || state.Error != "" {
		t.Fatalf("retry did not clear error: %#v", state)
	}
}

func TestNodeSyncContextCancelledSuccessfulReadIsNotApplied(t *testing.T) {
	useNodeSyncContextRegistry(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	RegisterSyncTopic("alpha", func(context.Context) error { t.Fatal("unexpected reload"); return nil })
	if syncNodeTopicsWithReader(ctx, func(context.Context, []string) (map[string]int64, error) {
		cancel()
		return map[string]int64{"sync_alpha": 8}, nil
	}) || len(NodeSyncStates()) != 0 {
		t.Fatal("cancelled read was applied")
	}
}

func TestNodeSyncContextCancelledReloadDoesNotAdvanceOrScheduleNext(t *testing.T) {
	useNodeSyncContextRegistry(t)
	old := NodeSyncTopicState{Revision: 4, AppliedAt: 10}
	nodeSync.states["alpha"] = old
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alpha, beta := 0, 0
	RegisterSyncTopic("alpha", func(context.Context) error { alpha++; cancel(); return nil })
	RegisterSyncTopic("beta", func(context.Context) error { beta++; return nil })
	read := func(context.Context, []string) (map[string]int64, error) {
		return map[string]int64{"sync_alpha": 8, "sync_beta": 3}, nil
	}
	if syncNodeTopicsWithReader(ctx, read) || alpha != 1 || beta != 0 || !reflect.DeepEqual(NodeSyncStates()["alpha"], old) {
		t.Fatal("cancelled reload advanced revision or scheduled more work")
	}
	RegisterSyncTopic("alpha", func(context.Context) error { alpha++; return nil })
	if !syncNodeTopicsWithReader(context.Background(), read) || alpha != 2 || beta != 1 {
		t.Fatal("uncertified reload was not retried after recovery")
	}
}

func TestNodeSyncContextReloadFailureRetainsRevision(t *testing.T) {
	useNodeSyncContextRegistry(t)
	nodeSync.states["alpha"] = NodeSyncTopicState{Revision: 4, AppliedAt: 10}
	RegisterSyncTopic("alpha", func(context.Context) error { return errors.New("load failure") })
	read := func(context.Context, []string) (map[string]int64, error) {
		return map[string]int64{"sync_alpha": 8}, nil
	}
	if !syncNodeTopicsWithReader(context.Background(), read) {
		t.Fatal("ordinary failed reload must remain reportable as an error")
	}
	state := NodeSyncStates()["alpha"]
	if state.Revision != 4 || state.AppliedAt != 10 || state.Error != "load failure" {
		t.Fatalf("failure advanced revision: %#v", state)
	}
	RegisterSyncTopic("alpha", func(context.Context) error { return nil })
	if !syncNodeTopicsWithReader(context.Background(), read) || NodeSyncStates()["alpha"].Revision != 8 {
		t.Fatal("recovery did not apply pending revision")
	}
}
