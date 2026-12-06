package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type syncContextConnector struct {
	query func(context.Context, string, []driver.NamedValue) (driver.Rows, error)
}

func (c *syncContextConnector) Connect(context.Context) (driver.Conn, error) {
	return &syncContextConn{c}, nil
}
func (*syncContextConnector) Driver() driver.Driver { return syncContextDriver{} }

type syncContextDriver struct{}

func (syncContextDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fixture connector only")
}

type syncContextConn struct{ connector *syncContextConnector }

func (*syncContextConn) Close() error              { return nil }
func (*syncContextConn) Begin() (driver.Tx, error) { return nil, errors.New("no transaction expected") }
func (*syncContextConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("direct revision read only")
}
func (c *syncContextConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.connector.query(ctx, query, args)
}

type syncContextRows struct{ sent bool }

func (*syncContextRows) Columns() []string { return []string{"max", "max"} }
func (*syncContextRows) Close() error      { return nil }
func (r *syncContextRows) Next(dst []driver.Value) error {
	if r.sent {
		return io.EOF
	}
	r.sent = true
	dst[0], dst[1] = int64(9), nil
	return nil
}

func useSyncContextDB(t *testing.T, query func(context.Context, string, []driver.NamedValue) (driver.Rows, error)) *sql.DB {
	t.Helper()
	sqlDB := sql.OpenDB(&syncContextConnector{query: query})
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	previous := DB
	DB = database
	t.Cleanup(func() { DB = previous; _ = sqlDB.Close() })
	return sqlDB
}

func TestLatestSystemTaskIDsContextPreCancelledAvoidsDatabase(t *testing.T) {
	previous := DB
	DB = nil
	t.Cleanup(func() { DB = previous })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, types := range [][]string{nil, {"sync_alpha"}} {
		ids, err := GetLatestSystemTaskIDsContext(ctx, types)
		if !errors.Is(err, context.Canceled) || ids != nil {
			t.Fatalf("cancelled read: %#v %v", ids, err)
		}
	}
}

func TestLatestSystemTaskIDsContextPreservesQueryAndLegacyWrapper(t *testing.T) {
	calls := 0
	useSyncContextDB(t, func(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
		calls++
		const want = `SELECT (SELECT MAX(id) FROM "system_tasks" WHERE type = $1), (SELECT MAX(id) FROM "system_tasks" WHERE type = $2)`
		if query != want || len(args) != 2 || args[0].Value != "sync_alpha" || args[1].Value != "sync_beta" {
			t.Fatalf("unexpected query %q %#v", query, args)
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		return &syncContextRows{}, nil
	})
	for _, read := range []func([]string) (map[string]int64, error){GetLatestSystemTaskIDs, func(types []string) (map[string]int64, error) {
		return GetLatestSystemTaskIDsContext(context.Background(), types)
	}} {
		ids, err := read([]string{"sync_alpha", "sync_beta"})
		if err != nil || len(ids) != 1 || ids["sync_alpha"] != 9 {
			t.Fatalf("unexpected revisions %#v %v", ids, err)
		}
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestLatestSystemTaskIDsContextCancelsDriverQuery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	useSyncContextDB(t, func(got context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
		cancel()
		select {
		case <-got.Done():
			return nil, got.Err()
		case <-time.After(time.Second):
			return nil, errors.New("query lost caller cancellation")
		}
	})
	ids, err := GetLatestSystemTaskIDsContext(ctx, []string{"sync_alpha"})
	if !errors.Is(err, context.Canceled) || ids != nil {
		t.Fatalf("query cancellation not returned: %#v %v", ids, err)
	}
}

func TestLatestSystemTaskIDsContextCancelsPoolWait(t *testing.T) {
	sqlDB := useSyncContextDB(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
		t.Fatal("pool wait unexpectedly reached query")
		return nil, errors.New("unexpected query")
	})
	sqlDB.SetMaxOpenConns(1)
	occupied, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	ids, err := GetLatestSystemTaskIDsContext(ctx, []string{"sync_alpha"})
	if !errors.Is(err, context.DeadlineExceeded) || ids != nil {
		t.Fatalf("pool cancellation not returned: %#v %v", ids, err)
	}
}
