package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestArrearsFloodFollowsTheRefusalRate(t *testing.T) {
	const user, threshold = 7301, 3
	t.Cleanup(func() { ClearArrearsFlood(user) })
	start := time.Unix(1_800_000_000, 0)
	refuse := func(at time.Time, times int) {
		for range times {
			NoteArrearsRefusal(user, at)
		}
	}
	active := func(at time.Time) bool {
		on, _ := ArrearsFloodActive(user, threshold, at)
		return on
	}

	refuse(start, threshold-1)
	assert.False(t, active(start.Add(time.Second)), "below the threshold every request reaches billing")

	refuse(start.Add(2*time.Second), 1)
	on, started := ArrearsFloodActive(user, threshold, start.Add(2*time.Second))
	assert.True(t, on)
	assert.True(t, started, "the first early refusal of a window is reported once")
	on, started = ArrearsFloodActive(user, threshold, start.Add(3*time.Second))
	assert.True(t, on)
	assert.False(t, started)

	// The next window carries the billing refusals and gives one request back
	// to billing as a probe.
	next := start.Add(arrearsFloodWindow + time.Second)
	assert.True(t, active(next))
	baseline, probing := ArrearsFloodProbe(user, threshold, next)
	assert.True(t, probing)
	CompleteArrearsFloodProbe(user, baseline)
	assert.False(t, active(next), "a probe accepted by billing releases the flood")

	assert.False(t, active(next), "a threshold of zero or an unknown user is never active")
	on, _ = ArrearsFloodActive(user, 0, next)
	assert.False(t, on)
}

func TestArrearsFloodProbeKeepsPaidFloodsActive(t *testing.T) {
	const user, threshold = 7303, 2
	t.Cleanup(func() { ClearArrearsFlood(user) })
	start := time.Unix(1_800_000_000, 0)
	for range threshold {
		NoteArrearsRefusal(user, start)
	}
	next := start.Add(arrearsFloodWindow + time.Second)
	on, _ := ArrearsFloodActive(user, threshold, next)
	assert.True(t, on)
	baseline, probing := ArrearsFloodProbe(user, threshold, next)
	assert.True(t, probing)
	NoteArrearsRefusal(user, next)
	CompleteArrearsFloodProbe(user, baseline)
	on, _ = ArrearsFloodActive(user, threshold, next)
	assert.True(t, on)
}

func TestArrearsFloodEndsWhenRequestsStopOrFundsReturn(t *testing.T) {
	const user, threshold = 7302, 2
	t.Cleanup(func() { ClearArrearsFlood(user) })
	start := time.Unix(1_800_000_000, 0)
	NoteArrearsRefusal(user, start)
	NoteArrearsRefusal(user, start)

	on, _ := ArrearsFloodActive(user, threshold, start.Add(time.Second))
	assert.True(t, on)
	ClearArrearsFlood(user)
	on, _ = ArrearsFloodActive(user, threshold, start.Add(time.Second))
	assert.False(t, on, "an account with funds again is let through at once")

	NoteArrearsRefusal(user, start)
	NoteArrearsRefusal(user, start)
	on, _ = ArrearsFloodActive(user, threshold, start.Add(2*arrearsFloodWindow))
	assert.False(t, on, "a flood that stopped two windows ago is forgotten")
}

func TestArrearsFloodDecisionBackoffAndRecovery(t *testing.T) {
	const user, threshold = 7304, 2
	t.Cleanup(func() { ClearArrearsFlood(user) })
	now := time.Unix(1_800_000_000, 0)
	NoteArrearsRefusal(user, now)
	NoteArrearsRefusal(user, now)
	on, _ := ArrearsFloodActive(user, threshold, now)
	assert.True(t, on)

	// (b) Intervals: 1s, 2s, 4s, 5s, 5s.
	for _, interval := range []time.Duration{
		time.Second,
		2 * time.Second,
		4 * time.Second,
		5 * time.Second,
		5 * time.Second,
	} {
		claim, _ := ClaimArrearsFloodCheck(user, now)
		assert.True(t, claim)
		assert.True(t, RecordArrearsFloodCheck(user, true, false, now))
		claim, refuse := ClaimArrearsFloodCheck(user, now.Add(interval-time.Millisecond))
		assert.False(t, claim)
		assert.True(t, refuse)
		now = now.Add(interval)
	}
	claim, _ := ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)

	// (c) Funds added: cleared at next due check, new flood starts at 1s again.
	assert.False(t, RecordArrearsFloodCheck(user, false, false, now))
	on, _ = ArrearsFloodActive(user, threshold, now)
	assert.False(t, on)

	NoteArrearsRefusal(user, now)
	NoteArrearsRefusal(user, now)
	on, _ = ArrearsFloodActive(user, threshold, now)
	assert.True(t, on)
	claim, _ = ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)
	assert.True(t, RecordArrearsFloodCheck(user, true, false, now))
	claim, refuse := ClaimArrearsFloodCheck(user, now.Add(999*time.Millisecond))
	assert.False(t, claim)
	assert.True(t, refuse)
	claim, _ = ClaimArrearsFloodCheck(user, now.Add(time.Second))
	assert.True(t, claim)
}

func TestArrearsFloodLookupErrorBehavior(t *testing.T) {
	const user, threshold = 7305, 2
	t.Cleanup(func() { ClearArrearsFlood(user) })
	now := time.Unix(1_800_000_000, 0)
	NoteArrearsRefusal(user, now)
	NoteArrearsRefusal(user, now)
	on, _ := ArrearsFloodActive(user, threshold, now)
	assert.True(t, on)

	// Lookup error with no confirmed decision lets the request through and
	// schedules the next check 1s later.
	claim, _ := ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)
	assert.False(t, RecordArrearsFloodCheck(user, false, true, now))
	claim, refuse := ClaimArrearsFloodCheck(user, now.Add(500*time.Millisecond))
	assert.False(t, claim)
	assert.False(t, refuse)

	// After a confirmed decision, a lookup error keeps refusing while within
	// the 10s confirmation bound and backs off.
	now = now.Add(time.Second)
	claim, _ = ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)
	assert.True(t, RecordArrearsFloodCheck(user, true, false, now))
	now = now.Add(2 * time.Second)
	claim, _ = ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)
	assert.True(t, RecordArrearsFloodCheck(user, false, true, now))
	claim, refuse = ClaimArrearsFloodCheck(user, now.Add(4*time.Second-time.Millisecond))
	assert.False(t, claim)
	assert.True(t, refuse)
	claim, _ = ClaimArrearsFloodCheck(user, now.Add(4*time.Second))
	assert.True(t, claim)
}

func TestArrearsFloodProbeAcceptedClearsDecisionState(t *testing.T) {
	const user, threshold = 7306, 2
	t.Cleanup(func() { ClearArrearsFlood(user) })
	now := time.Unix(1_800_000_000, 0)
	NoteArrearsRefusal(user, now)
	NoteArrearsRefusal(user, now)
	on, _ := ArrearsFloodActive(user, threshold, now)
	assert.True(t, on)
	claim, _ := ClaimArrearsFloodCheck(user, now)
	assert.True(t, claim)
	assert.True(t, RecordArrearsFloodCheck(user, true, false, now))

	// Carried window probe accepted by billing clears the decision state.
	next := now.Add(arrearsFloodWindow)
	on, _ = ArrearsFloodActive(user, threshold, next)
	assert.True(t, on)
	baseline, probing := ArrearsFloodProbe(user, threshold, next)
	assert.True(t, probing)
	CompleteArrearsFloodProbe(user, baseline)

	on, _ = ArrearsFloodActive(user, threshold, next)
	assert.False(t, on)
	claim, refuse := ClaimArrearsFloodCheck(user, next)
	assert.False(t, claim)
	assert.False(t, refuse)
}
