package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// A busy wallet cannot block another account's intake. Releasing the lock
// after the first timeout must let the original events recover automatically.
func TestSpeedInboxHotWalletTimeoutAndRecovery(t *testing.T) {
	q, hot := inboxFixture(t)
	cold := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DELETE FROM speed_billing_inbox WHERE user_id=?", cold.user.Id).Error)
	})
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.DBTimeout = 300 * time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	var u User
	require.NoError(t, lockForUpdate(tx).First(&u, hot.user.Id).Error)
	events := make([]SpeedBillingEvent, 96)
	for i := range events {
		events[i] = hot.event(fmt.Sprint("burst", i), 5)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(events))
	for i, event := range events {
		wg.Go(func() { errs[i] = q.accept(event) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, q.accept(cold.event("other", 11)))
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); wg.Wait() }()
	for range 4 {
		wg.Go(func() { q.process(ctx) })
	}
	count := func(user int, condition string) int {
		var n int
		if DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE user_id=? AND "+condition, user).Scan(&n).Error != nil {
			return -1
		}
		return n
	}
	require.Eventually(t, func() bool {
		return count(cold.user.Id, "state='done'") == 1 && count(hot.user.Id, "attempts>0") > 0
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, tx.Rollback().Error)
	require.Eventually(t, func() bool {
		return count(hot.user.Id, "state='done'") == len(events)
	}, 12*time.Second, 30*time.Millisecond)
	require.NoError(t, DB.First(&u, hot.user.Id).Error)
	require.Equal(t, 10000-5*len(events), u.Quota)
	require.Equal(t, len(events), u.RequestCount)
}
