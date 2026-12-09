package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStreamingTimeoutSeconds(t *testing.T) {
	for input, want := range map[string]int{
		"": 300, "0": 300, "-1": 300, "9223372037": 300, "1": 1, "3600": 3600,
	} {
		t.Setenv("STREAMING_TIMEOUT", input)
		assert.Equal(t, want, streamingTimeoutSeconds(), "configured seconds %q", input)
	}
}
