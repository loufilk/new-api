package controller

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRelayWritesBodyRefusalAfterSlowUpload(t *testing.T) {
	previous := common.GetRelayAdmissionConfig()
	t.Cleanup(func() { common.SetRelayAdmissionConfig(previous) })
	config := previous
	config.BodyReadGrace, config.BodyReadMinBytesPerSec = 50*time.Millisecond, 1<<20
	common.SetRelayAdmissionConfig(config)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/v1beta/models/*path", func(c *gin.Context) {
		Relay(c, types.RelayFormatGemini)
	})
	engine.POST("/v1/audio/transcriptions", func(c *gin.Context) {
		Relay(c, types.RelayFormatOpenAIAudio)
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name, path, contentType, body string
	}{
		{"relay body", "/v1beta/models/gemini-pro:generateContent", "application/json", `{"contents":`},
		{"multipart body", "/v1/audio/transcriptions", "multipart/form-data; boundary=xyz", "--xyz\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper-1\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := net.Dial("tcp", server.Listener.Addr().String())
			require.NoError(t, err)
			defer conn.Close()
			_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: gateway\r\nContent-Type: %s\r\nContent-Length: 1000\r\nConnection: close\r\n\r\n%s", tc.path, tc.contentType, tc.body)
			require.NoError(t, err)

			response, err := http.ReadResponse(bufio.NewReader(conn), nil)
			require.NoError(t, err)
			defer response.Body.Close()
			responseBody, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.Equal(t, http.StatusRequestTimeout, response.StatusCode)
			require.NotEmpty(t, responseBody)
		})
	}
}
