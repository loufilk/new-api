package pluginkit

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClientRequestHeadersExcludesWebSocketGatewayCredential(t *testing.T) {
	headers := http.Header{
		"Authorization":          {"Bearer gateway-secret"},
		"Sec-WebSocket-Protocol": {"realtime, openai-insecure-api-key.gateway-secret"},
		"sec-websocket-protocol": {"openai-insecure-api-key.second-secret"},
		"X-Request-Id":           {"public-request-id"},
		"Content-Type":           {"application/json"},
	}
	got := ClientRequestHeaders(headers)
	require.NotContains(t, got, "Authorization")
	require.NotContains(t, got, "Sec-Websocket-Protocol")
	require.Equal(t, "public-request-id", got["X-Request-Id"])
	require.Equal(t, "application/json", got["Content-Type"])
}
