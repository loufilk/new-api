package model

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestSpeedInboxGroupedAcceptsAndSettlesAsSingleRows(t *testing.T) {
	q, first := inboxFixture(t)
	second := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DELETE FROM speed_billing_inbox WHERE user_id=?", second.user.Id).Error)
	})
	previous := common.GetSpeedBillingPerformanceConfig()
	common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{InboxGroupCommitMs: 50})
	t.Cleanup(func() { common.SetSpeedBillingPerformanceConfig(previous) })

	events := make([]SpeedBillingEvent, 0, 18)
	for i := range 12 {
		events = append(events, first.event(fmt.Sprintf("group-first-%d", i), 3))
	}
	for i := range 6 {
		events = append(events, second.event(fmt.Sprintf("group-second-%d", i), 4))
	}
	errs := make([]error, len(events))
	var wg sync.WaitGroup
	for i := range events {
		wg.Go(func() { errs[i] = q.accept(events[i]) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	var count int64
	require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id LIKE 'spend:speed-request-%-group-%' AND state='pending'").Scan(&count).Error)
	require.EqualValues(t, len(events), count)
	for _, event := range events {
		payload, err := common.Marshal(event)
		require.NoError(t, err)
		var digest string
		require.NoError(t, DB.Raw("SELECT digest FROM speed_billing_inbox WHERE event_id=?", event.EventID).Scan(&digest).Error)
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(payload)), digest)
	}

	claimed := make([][]speedInboxRow, 0, 2)
	for len(claimed) < 2 {
		batch, err := q.claim(t.Context())
		require.NoError(t, err)
		if len(batch) == 0 {
			break
		}
		claimed = append(claimed, batch)
		require.NoError(t, q.deliver(batch))
		require.NoError(t, q.finish(t.Context(), batch, true))
	}
	require.Len(t, claimed, 2)
	var firstUser User
	require.NoError(t, DB.First(&firstUser, first.user.Id).Error)
	require.Equal(t, 12, firstUser.RequestCount)
	require.Equal(t, 10000-36, firstUser.Quota)
	var secondUser User
	require.NoError(t, DB.First(&secondUser, second.user.Id).Error)
	require.Equal(t, 6, secondUser.RequestCount)
	require.Equal(t, 10000-24, secondUser.Quota)
}

func TestSpeedInboxGroupedAcceptConflictSemantics(t *testing.T) {
	q, f := inboxFixture(t)
	previous := common.GetSpeedBillingPerformanceConfig()
	common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{InboxGroupCommitMs: 50})
	t.Cleanup(func() { common.SetSpeedBillingPerformanceConfig(previous) })

	event := f.event("same", 3)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = q.accept(event) })
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	var count int64
	require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id=?", event.EventID).Scan(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, q.accept(event))

	conflictEvent := f.event("conflict", 3)
	other := conflictEvent
	other.Quota = 9
	errs = make([]error, 2)
	wg = sync.WaitGroup{}
	wg.Go(func() { errs[0] = q.accept(conflictEvent) })
	wg.Go(func() { errs[1] = q.accept(other) })
	wg.Wait()
	var accepted SpeedBillingEvent
	var rejected error
	if errs[0] == nil {
		accepted, rejected = conflictEvent, errs[1]
	} else {
		accepted, rejected = other, errs[0]
	}
	require.True(t, (errs[0] == nil) != (errs[1] == nil))
	require.ErrorIs(t, rejected, errSpeedInboxConflict)
	// The first arrival remains the accepted payload, while the retry with the
	// different digest is rejected.
	var digest string
	payload, err := common.Marshal(accepted)
	require.NoError(t, err)
	require.NoError(t, DB.Raw("SELECT digest FROM speed_billing_inbox WHERE event_id=?", conflictEvent.EventID).Scan(&digest).Error)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(payload)), digest)
	require.NoError(t, q.accept(accepted))
	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET state='review' WHERE event_id=?", conflictEvent.EventID).Error)
	require.ErrorIs(t, q.accept(conflictEvent), errSpeedInboxConflict)
}

func TestSpeedInboxGroupedInsertFallsBackPerRow(t *testing.T) {
	q, f := inboxFixture(t)
	good := f.event("fallback-good", 3)
	bad := f.event("fallback-bad", 3)
	bad.EventID = strings.Repeat("x", 129)
	entries := make([]*speedInboxAcceptEntry, 0, 2)
	for _, event := range []SpeedBillingEvent{good, bad} {
		payload, err := common.Marshal(event)
		require.NoError(t, err)
		entries = append(entries, &speedInboxAcceptEntry{event: event, payload: payload,
			digest: fmt.Sprintf("%x", sha256.Sum256(payload)), deadline: time.Now().Add(time.Second), result: make(chan error, 1)})
	}
	q.acceptBatch.execute(entries)
	require.NoError(t, <-entries[0].result)
	badErr := <-entries[1].result
	require.Error(t, badErr)
	require.NotErrorIs(t, badErr, errSpeedInboxConflict)
	var count int64
	require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id=?", good.EventID).Scan(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, DB.Raw("SELECT count(*) FROM speed_billing_inbox WHERE event_id=?", bad.EventID).Scan(&count).Error)
	require.Zero(t, count)
	var state, digest string
	require.NoError(t, DB.Raw("SELECT state,digest FROM speed_billing_inbox WHERE event_id=?", good.EventID).Row().Scan(&state, &digest))
	require.Equal(t, "pending", state)
	payload, err := common.Marshal(good)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(payload)), digest)
}

func TestSpeedInboxSettleLingerWaitsForHeadAndKeepsUserBatch(t *testing.T) {
	q, f := inboxFixture(t)
	other := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
	t.Cleanup(func() {
		require.NoError(t, DB.Exec("DELETE FROM speed_billing_inbox WHERE user_id=?", other.user.Id).Error)
	})
	previous := common.GetSpeedBillingPerformanceConfig()
	common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{SettleLingerMs: 5000})
	t.Cleanup(func() { common.SetSpeedBillingPerformanceConfig(previous) })

	first := f.event("linger-first", 3)
	second := f.event("linger-second", 3)
	third := other.event("linger-other", 3)
	for _, event := range []SpeedBillingEvent{first, second, third} {
		require.NoError(t, q.accept(event))
	}
	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET due=now() WHERE event_id IN ?", []string{first.EventID, second.EventID, third.EventID}).Error)
	batch, err := q.claim(t.Context())
	require.NoError(t, err)
	require.Empty(t, batch)
	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET due=now()-interval '6 seconds' WHERE event_id=?", first.EventID).Error)
	batch, err = q.claim(t.Context())
	require.NoError(t, err)
	require.Len(t, batch, 2)
	require.Equal(t, f.user.Id, batch[0].UserID)
	require.Equal(t, f.user.Id, batch[1].UserID)
	require.NoError(t, q.finish(t.Context(), batch, false))
	batch, err = q.claim(t.Context())
	require.NoError(t, err)
	require.Empty(t, batch)

	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET due=now()-interval '6 seconds', attempts=1 WHERE event_id=?", first.EventID).Error)
	batch, err = q.claim(t.Context())
	require.NoError(t, err)
	require.Len(t, batch, 1)
	require.Equal(t, first.EventID, batch[0].EventID)
	require.Equal(t, 1, batch[0].Attempts)
	require.NoError(t, q.finish(t.Context(), batch, false))
	var attempts, seconds int
	require.NoError(t, DB.Raw("SELECT attempts,round(extract(epoch from (due-now())))::integer FROM speed_billing_inbox WHERE event_id=?", first.EventID).Row().Scan(&attempts, &seconds))
	require.Equal(t, 2, attempts)
	require.InDelta(t, 5, seconds, 1)
}
