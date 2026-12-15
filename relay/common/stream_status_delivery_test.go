package common

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeliveryCancellationPreservesUpstreamDiagnostics(t *testing.T) {
	var nilStatus *StreamStatus
	nilStatus.MarkDeliveryCancelled(io.ErrClosedPipe)
	s := NewStreamStatus()
	s.MarkNoEvent("", 0)
	s.SetEndReason(StreamEndReasonEOF, nil)
	s.MarkDeliveryCancelled(nil)
	assert.True(t, s.EndedWithoutEvent())
	assert.False(t, s.ClientGone())
	s.MarkDeliveryCancelled(io.ErrClosedPipe)
	assert.False(t, s.EndedWithoutEvent())
	assert.True(t, s.ClientGone())
	assert.Equal(t, StreamEndReasonEOF, s.EndReason)
	assert.Equal(t, string(ResponseOutcomeCancelled), s.ResponseOutcome())

	s = NewStreamStatus()
	s.MarkCompleted()
	s.MarkCancelled()
	assert.Equal(t, string(ResponseOutcomeCompleted), s.ResponseOutcome())
	s.MarkDeliveryCancelled(io.ErrClosedPipe)
	s.MarkDeliveryCancelled(io.ErrShortWrite)
	s.MarkCompleted()
	assert.ErrorIs(t, s.EndError, io.ErrClosedPipe)
	assert.Equal(t, string(ResponseOutcomeCancelled), s.ResponseOutcome())

	s = NewStreamStatus()
	s.MarkIncomplete("length")
	s.MarkDeliveryCancelled(io.ErrShortWrite)
	assert.Equal(t, string(ResponseOutcomeIncomplete), s.ResponseOutcome())
	assert.Equal(t, "length", s.OutcomeSnapshot().IncompleteReason)
	s.MarkFailed("provider", "error", 502)
	s.MarkDeliveryCancelled(io.ErrShortWrite)
	assert.Equal(t, string(ResponseOutcomeFailed), s.ResponseOutcome())
	assert.Equal(t, "provider", s.OutcomeSnapshot().ErrorCode)
}
