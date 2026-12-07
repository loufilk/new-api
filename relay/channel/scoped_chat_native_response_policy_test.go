package channel

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScopedChatNativeResponsePolicyDisallowsAnyContentEncodingField(t *testing.T) {
	for _, header := range []http.Header{
		nil,
		{},
		{"Content-Type": {"application/json"}},
	} {
		require.False(t, scopedChatNativeHasContentEncoding(header))
	}
	for _, header := range []http.Header{
		{"Content-Encoding": {"gzip"}},
		{"Content-Encoding": {"identity"}},
		{"Content-Encoding": {""}},
		{"content-encoding": {"identity"}},
		{"Content-Encoding": {"gzip", "identity"}},
	} {
		require.True(t, scopedChatNativeHasContentEncoding(header))
	}
}
