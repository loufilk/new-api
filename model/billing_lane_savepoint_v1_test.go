package model

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SOURCE ONLY, NOT RUN. Fault-injected transport specification, not evidence
// that PostgreSQL, its driver or durability has passed a real failure test.
type laneV1FaultTx struct {
	commands        []string
	contextErrors   []error
	releases        int
	releaseFailAt   int
	rollbackToFails bool
	rolledBack      bool
	committed       bool
}

func (f *laneV1FaultTx) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (f *laneV1FaultTx) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("unexpected query")
}
func (f *laneV1FaultTx) QueryRowContext(context.Context, string, ...any) *sql.Row { return &sql.Row{} }
func (f *laneV1FaultTx) Commit() error                                            { f.committed = true; return nil }
func (f *laneV1FaultTx) Rollback() error                                          { f.rolledBack = true; return nil }
func (f *laneV1FaultTx) ExecContext(ctx context.Context, q string, _ ...any) (sql.Result, error) {
	f.commands = append(f.commands, q)
	f.contextErrors = append(f.contextErrors, ctx.Err())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if strings.HasPrefix(q, "ROLLBACK TO SAVEPOINT ") && f.rollbackToFails {
		return nil, errors.New("injected rollback-to failure")
	}
	if strings.HasPrefix(q, "RELEASE SAVEPOINT ") {
		f.releases++
		if f.releases == f.releaseFailAt {
			return nil, errors.New("injected release failure")
		}
	}
	return laneV1Result{}, nil
}

type laneV1Result struct{}

func (laneV1Result) LastInsertId() (int64, error) { return 0, nil }
func (laneV1Result) RowsAffected() (int64, error) { return 1, nil }
func laneV1FaultHandle(t *testing.T, f *laneV1FaultTx, ctx context.Context) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: f}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	return db.WithContext(ctx)
}

func TestBillingLaneV1SavepointCancelledBusinessStillRollsBack(t *testing.T) {
	f := &laneV1FaultTx{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := laneV1FaultHandle(t, f, ctx)
	err := withBillingLaneV1Savepoint(db, func(*gorm.DB) error { cancel(); return context.Canceled })
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, f.commands, 3)
	require.True(t, strings.HasPrefix(f.commands[1], "ROLLBACK TO SAVEPOINT "))
	require.True(t, strings.HasPrefix(f.commands[2], "RELEASE SAVEPOINT "))
	require.NoError(t, f.contextErrors[1], "rollback must not inherit cancelled business context")
	require.NoError(t, f.contextErrors[2])
	require.False(t, f.rolledBack)
	require.False(t, f.committed)
}

func TestBillingLaneV1SavepointCleanupFailuresAbortOuter(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rollbackTo    bool
		releaseFailAt int
		businessFails bool
		wantAbort     bool
	}{
		{"rollback-to-fails", true, 0, true, true},
		{"cleanup-release-fails", false, 1, true, true},
		{"initial-release-fails-cleanup-succeeds", false, 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &laneV1FaultTx{rollbackToFails: tc.rollbackTo, releaseFailAt: tc.releaseFailAt}
			db := laneV1FaultHandle(t, f, context.Background())
			business := errors.New("business failure")
			err := withBillingLaneV1Savepoint(db, func(*gorm.DB) error {
				if tc.businessFails {
					return business
				}
				return nil
			})
			require.Error(t, err)
			if tc.businessFails {
				require.ErrorIs(t, err, business)
			}
			require.Equal(t, tc.wantAbort, f.rolledBack)
			require.False(t, f.committed, "primitive never owns commit")
			require.Contains(t, strings.Join(f.commands, "\n"), "ROLLBACK TO SAVEPOINT ")
		})
	}
}

func TestBillingLaneV1SavepointPanicPropagatesAfterRollback(t *testing.T) {
	f := &laneV1FaultTx{}
	db := laneV1FaultHandle(t, f, context.Background())
	require.PanicsWithValue(t, "fixture panic", func() { _ = withBillingLaneV1Savepoint(db, func(*gorm.DB) error { panic("fixture panic") }) })
	require.Len(t, f.commands, 3)
	require.True(t, strings.HasPrefix(f.commands[1], "ROLLBACK TO SAVEPOINT "))
	require.False(t, f.committed)
}
