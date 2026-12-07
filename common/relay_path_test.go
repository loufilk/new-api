package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeRelayPathPreservesNonPlaygroundPaths(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"/pg/chat/completions", "/v1/chat/completions"},
		{"/pg/responses", "/v1/responses"},
		{"/v1/chat/completions", "/v1/chat/completions"},
		{"/v1beta/models/model:generateContent", "/v1beta/models/model:generateContent"},
		{"/pg", "/pg"}, {"/pgraph/chat", "/pgraph/chat"},
		{"/custom/pg/chat", "/custom/pg/chat"}, {"", ""},
	} {
		t.Run(tc.input, func(t *testing.T) { assert.Equal(t, tc.want, NormalizeRelayPath(tc.input)) })
	}
}
