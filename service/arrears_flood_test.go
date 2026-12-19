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
	refuse(start.Add(3*time.Second), threshold)
	on, started = ArrearsFloodActive(user, threshold, start.Add(3*time.Second))
	assert.True(t, on)
	assert.False(t, started)

	// The window ended with a full threshold of refusals of its own: the
	// flood carries over without sending requests back to billing.
	next := start.Add(arrearsFloodWindow + time.Second)
	assert.True(t, active(next))

	// Fewer refusals than the threshold in the carried window end the flood.
	refuse(next.Add(time.Second), threshold-1)
	assert.False(t, active(next.Add(arrearsFloodWindow)))
	assert.False(t, active(next.Add(arrearsFloodWindow+time.Second)))

	assert.False(t, active(next), "a threshold of zero or an unknown user is never active")
	on, _ = ArrearsFloodActive(user, 0, next)
	assert.False(t, on)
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
