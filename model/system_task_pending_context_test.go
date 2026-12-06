package model

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The existing PostgreSQL-dialect connector uses real database/sql pool
// semantics but never connects to a database. Lease writes are out of scope.
type pendingSystemTaskContextRows struct {
	columns []string
	values  []driver.Value
}

func (r *pendingSystemTaskContextRows) Columns() []string { return r.columns }
func (*pendingSystemTaskContextRows) Close() error        { return nil }
func (r *pendingSystemTaskContextRows) Next(dest []driver.Value) error {
	if r.values == nil {
		return io.EOF
	}
	copy(dest, r.values)
	r.values = nil
	return nil
}

func TestEarliestPendingSystemTasksContextKeepsTwoSelectsAndLegacyWrapper(t *testing.T) {
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	want := ctx
	useSyncContextDB(t, func(got context.Context, sql string, args []driver.NamedValue) (driver.Rows, error) {
		require.Equal(t, want, got)
		require.NoError(t, got.Err())
		if calls == 0 {
			require.Contains(t, sql, "MIN(id)")
			require.Contains(t, strings.ToUpper(sql), "GROUP BY")
			require.Len(t, args, 2)
			require.Equal(t, "test_pending_context", args[0].Value)
			require.Equal(t, string(SystemTaskStatusPending), args[1].Value)
			calls++
			return &pendingSystemTaskContextRows{columns: []string{"min"}, values: []driver.Value{int64(9)}}, nil
		}
		require.Contains(t, strings.ToUpper(sql), "SELECT")
		require.Contains(t, sql, "id IN")
		require.Len(t, args, 1)
		require.Equal(t, int64(9), args[0].Value)
		calls++
		return &pendingSystemTaskContextRows{
			columns: []string{"id", "task_id", "type"},
			values:  []driver.Value{int64(9), "task-context-9", "test_pending_context"},
		}, nil
	})
	for _, load := range []func([]string) (map[string]*SystemTask, error){
		func(types []string) (map[string]*SystemTask, error) {
			return FindEarliestPendingSystemTasksContext(ctx, types)
		},
		FindEarliestPendingSystemTasks,
	} {
		calls = 0
		tasks, err := load([]string{"test_pending_context"})
		require.NoError(t, err)
		require.Equal(t, 2, calls)
		require.Len(t, tasks, 1)
		require.NotNil(t, tasks["test_pending_context"])
		require.Equal(t, "task-context-9", tasks["test_pending_context"].TaskID)
		want = context.Background()
	}
}

func TestEarliestPendingSystemTasksContextCancelsEitherSelect(t *testing.T) {
	for _, target := range []struct {
		name  string
		query int
	}{{"id-discovery", 1}, {"task-load", 2}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			useSyncContextDB(t, func(got context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
				calls++
				if calls == target.query {
					cancel()
					if got.Err() == nil {
						return nil, errors.New("query lost scheduler cancellation")
					}
					return nil, got.Err()
				}
				return &pendingSystemTaskContextRows{columns: []string{"min"}, values: []driver.Value{int64(9)}}, nil
			})
			tasks, err := FindEarliestPendingSystemTasksContext(ctx, []string{"test_pending_context"})
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, tasks)
			require.Equal(t, target.query, calls)
		})
	}
}

func TestEarliestPendingSystemTasksContextCancelsPoolWait(t *testing.T) {
	pool := useSyncContextDB(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
		t.Error("pool cancellation unexpectedly reached a query")
		return nil, errors.New("unexpected query")
	})
	pool.SetMaxOpenConns(1)
	occupied, err := pool.Conn(context.Background())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	joined := make(chan struct{})
	defer func() {
		cancel()
		// Even the failure case must release the slot and join the fixture
		// reader before the helper restores the package's shared DB handle.
		_ = occupied.Close()
		<-joined
	}()
	go func() {
		defer close(joined)
		_, err := FindEarliestPendingSystemTasksContext(ctx, []string{"test_pending_context"})
		result <- err
	}()
	require.Eventually(t, func() bool { return pool.Stats().WaitCount == 1 }, time.Second, time.Millisecond)
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("cancelled scheduler did not return from pool wait")
	}
}

func TestEarliestPendingSystemTasksContextPreCancelledAvoidsDatabase(t *testing.T) {
	previous := DB
	DB = nil
	t.Cleanup(func() { DB = previous })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tasks, err := FindEarliestPendingSystemTasksContext(ctx, []string{"test_pending_context"})
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, tasks)
}
