package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func inboxFixture(t *testing.T) (*speedInbox, speedBillingFixture) {
	t.Helper()
	f := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
	require.NoError(t, MigrateSpeedBillingInbox(DB))
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DELETE FROM speed_billing_inbox WHERE user_id=?", f.user.Id).Error)
	})
	// Claims in these tests are immediate; the settle linger and the group
	// commit window are set by the tests that exercise them.
	previous := common.GetSpeedBillingPerformanceConfig()
	common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{})
	t.Cleanup(func() { common.SetSpeedBillingPerformanceConfig(previous) })
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	t.Setenv("SQL_DSN", os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	t.Setenv("SPEED_BILLING_INBOX_DIR", dir)
	t.Setenv("SPEED_BILLING_INBOX_WORKER", "1")
	q, err := openSpeedInbox(t.Context(), common.SpeedBillingConfigSnapshot(), true)
	require.NoError(t, err)
	t.Cleanup(q.close)
	return q, f
}

func TestSpeedInboxPoolKeepsConnectionsIdleAtItsMaximum(t *testing.T) {
	q, _ := inboxFixture(t)
	pool, err := q.db.DB()
	require.NoError(t, err)
	maximum := pool.Stats().MaxOpenConnections
	connections := make([]*sql.Conn, maximum)
	for i := range connections {
		connections[i], err = pool.Conn(t.Context())
		require.NoError(t, err)
	}
	for _, connection := range connections {
		require.NoError(t, connection.Close())
	}
	stats := pool.Stats()
	require.Zero(t, stats.MaxIdleClosed)
	require.Equal(t, maximum, stats.OpenConnections)
}

func runSpeedInboxGroupCommitModes(t *testing.T, body func(*testing.T)) {
	t.Helper()
	for _, milliseconds := range []int{0, 2} {
		t.Run(fmt.Sprintf("group_commit_%d", milliseconds), func(t *testing.T) {
			previous := common.GetSpeedBillingPerformanceConfig()
			common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{InboxGroupCommitMs: milliseconds})
			t.Cleanup(func() { common.SetSpeedBillingPerformanceConfig(previous) })
			body(t)
		})
	}
}

func TestSpeedInboxCrashReplayAndUpgrade(t *testing.T) {
	runSpeedInboxGroupCommitModes(t, func(t *testing.T) {
		q, f := inboxFixture(t)
		ctx := t.Context()
		e := f.event("crash", 25)
		require.NoError(t, q.accept(e))
		require.NoError(t, MigrateSpeedBillingInbox(DB))
		require.NoError(t, q.accept(e))
		other := e
		other.Quota++
		require.ErrorIs(t, q.accept(other), errSpeedInboxConflict)
		b, err := q.claim(ctx)
		require.NoError(t, err)
		require.Len(t, b, 1)
		require.NoError(t, q.deliver(b))
		// Commit completed, but the process died before marking the job done.
		require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET due=now() WHERE user_id=?", f.user.Id).Error)
		b2, err := q.claim(ctx)
		require.NoError(t, err)
		require.Len(t, b2, 1)
		require.NotEqual(t, b[0].Lease, b2[0].Lease)
		require.Error(t, q.finish(ctx, b, true))
		require.NoError(t, q.deliver(b2))
		require.NoError(t, q.finish(ctx, b2, true))
		require.NoError(t, q.accept(e))
		var user User
		require.NoError(t, DB.First(&user, f.user.Id).Error)
		require.Equal(t, 9975, user.Quota)
		require.Equal(t, 1, user.RequestCount)
		var n int64
		require.NoError(t, DB.Model(&BalanceLedger{}).Where("request_id=?", e.RequestID).Count(&n).Error)
		require.EqualValues(t, 1, n)
		require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE user_id=? AND state='done' AND payload=''", f.user.Id).Scan(&n).Error)
		require.EqualValues(t, 1, n)
	})
}

func TestSpeedInboxDiskFailoverAndRestart(t *testing.T) {
	runSpeedInboxGroupCommitModes(t, func(t *testing.T) {
		q, f := inboxFixture(t)
		q.close()
		e := f.event("disk", 31)
		require.NoError(t, q.accept(e))
		require.NoError(t, q.accept(e))
		files, err := os.ReadDir(q.dir)
		require.NoError(t, err)
		require.Len(t, files, 1)
		payload, err := common.Marshal(e)
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("%x.event", sha256.Sum256(payload)), files[0].Name())
		require.NoError(t, os.WriteFile(filepath.Join(q.dir, "bad.event"), []byte("invalid"), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(q.dir, ".writing-partial"), nil, 0600))
		stop, err := StartSpeedBilling(context.Background(), true)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, stop(context.Background())) })
		require.Eventually(t, func() bool {
			var n int64
			return DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id=? AND state='done'", e.EventID).Scan(&n).Error == nil && n == 1
		}, 6*time.Second, 30*time.Millisecond)
		require.FileExists(t, filepath.Join(q.dir, "bad.event.review"))
		require.FileExists(t, filepath.Join(q.dir, ".writing-partial"))
		_, err = os.Stat(filepath.Join(q.dir, files[0].Name()))
		require.ErrorIs(t, err, os.ErrNotExist)
		require.NoError(t, EnqueueSpeedBilling(t.Context(), e))
		var user User
		require.NoError(t, DB.First(&user, f.user.Id).Error)
		require.Equal(t, 9969, user.Quota)
		require.Equal(t, 1, user.RequestCount)
	})
}

func TestSpeedInboxSameAccountBatchAndIsolation(t *testing.T) {
	runSpeedInboxGroupCommitModes(t, func(t *testing.T) {
		q, f := inboxFixture(t)
		ctx := t.Context()
		for i := range 150 {
			require.NoError(t, q.accept(f.event(fmt.Sprint(i), 3)))
		}
		var wg sync.WaitGroup
		batches := make([][]speedInboxRow, 6)
		errs := make([]error, 6)
		for i := range batches {
			wg.Go(func() { batches[i], errs[i] = q.claim(ctx) })
		}
		wg.Wait()
		var claimed []speedInboxRow
		for i, b := range batches {
			require.NoError(t, errs[i])
			if len(b) > 0 {
				require.Empty(t, claimed)
				claimed = b
			}
		}
		require.Len(t, claimed, 128)
		g := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
		t.Cleanup(func() {
			require.NoError(t, DB.Exec("DELETE FROM speed_billing_inbox WHERE user_id=?", g.user.Id).Error)
		})
		require.NoError(t, q.accept(g.event("independent", 4)))
		other, err := q.claim(ctx)
		require.NoError(t, err)
		require.Len(t, other, 1)
		require.Equal(t, g.user.Id, other[0].UserID)
		require.NoError(t, q.deliver(other))
		require.NoError(t, q.finish(ctx, other, true))
		require.NoError(t, q.deliver(claimed))
		require.NoError(t, q.finish(ctx, claimed, true))
		tail, err := q.claim(ctx)
		require.NoError(t, err)
		require.Len(t, tail, 22)
		require.NoError(t, q.deliver(tail))
		require.NoError(t, q.finish(ctx, tail, true))
		var user User
		require.NoError(t, DB.First(&user, f.user.Id).Error)
		require.Equal(t, 9550, user.Quota)
		require.Equal(t, 150, user.RequestCount)
	})
}

func TestSpeedInboxRetryAndReview(t *testing.T) {
	q, f := inboxFixture(t)
	e := f.event("poison", 2)
	require.NoError(t, q.accept(e))
	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET payload='corrupt' WHERE event_id=?", e.EventID).Error)
	for i, delay := range []int{1, 5, 30, 120, 600, 600} {
		b, err := q.claim(t.Context())
		require.NoError(t, err)
		require.Len(t, b, 1)
		require.Equal(t, i, b[0].Attempts)
		require.ErrorIs(t, q.deliver(b), errSpeedInboxConflict)
		require.NoError(t, q.finish(t.Context(), b, false))
		var seconds int
		require.NoError(t, DB.Raw("SELECT round(extract(epoch from (due-now())))::integer FROM speed_billing_inbox WHERE event_id=?", e.EventID).Scan(&seconds).Error)
		require.InDelta(t, delay, seconds, 1)
		require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET due=now() WHERE event_id=?", e.EventID).Error)
	}
	last, err := q.claim(t.Context())
	require.NoError(t, err)
	require.Empty(t, last)
	require.ErrorIs(t, q.accept(e), errSpeedInboxConflict)
	var n int64
	require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id=? AND state='review' AND attempts=6", e.EventID).Scan(&n).Error)
	require.EqualValues(t, 1, n)
}
