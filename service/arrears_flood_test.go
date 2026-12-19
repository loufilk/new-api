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
