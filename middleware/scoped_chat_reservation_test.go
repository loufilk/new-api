package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const scopedChatFixtureBody = `{"model":"gpt-4.1","messages":[{"role":"user","content":"https://invalid.example/plain-text-not-fetch"}],"max_tokens":8}`

type scopedChatReadProbe struct {
	reader        io.Reader
	reads, closes int
}

func (p *scopedChatReadProbe) Read(b []byte) (int, error) {
	n, err := p.reader.Read(b)
	p.reads += n
	return n, err
}
func (p *scopedChatReadProbe) Close() error { p.closes++; return nil }

// These synthetic source fixtures intentionally do not use t.Parallel. They
// own startup targets for this test process and clear them during cleanup.
func scopedChatFixturePolicy(t *testing.T, targets, mode, plugins string) {
	t.Helper()
	var oldPlugins []byte
	var marshalErr error
	old := config.Snapshot(config.GlobalConfig, operation_setting.GetQuotaSetting(), func(q *operation_setting.QuotaSetting) operation_setting.QuotaSetting {
		oldPlugins, marshalErr = common.Marshal(request_plugin_setting.GetInstances())
		return operation_setting.QuotaSetting{OutputReserveMode: q.OutputReserveMode}
	})
	require.NoError(t, marshalErr)
	set := func(group, key, value string) {
		found, err := config.GlobalConfig.Update(group, map[string]string{key: value})
		require.NoError(t, err)
		require.True(t, found)
	}
	t.Cleanup(func() {
		require.NoError(t, service.ConfigureTextOutputReservationTargets(""))
		set("quota_setting", "output_reserve_mode", old.OutputReserveMode)
		set("request_plugin_setting", "instances", string(oldPlugins))
	})
	set("quota_setting", "output_reserve_mode", mode)
	set("request_plugin_setting", "instances", plugins)
	require.NoError(t, service.ConfigureTextOutputReservationTargets(targets))
}

func scopedChatFixtureAuth(c *gin.Context) {
	common.SetContextKey(c, constant.ContextKeyUserId, 7)
	common.SetContextKey(c, constant.ContextKeyTokenId, 11)
	c.Next()
}

func TestScopedChatExportedGuardIsByteTransparentAndDoesNotPin(t *testing.T) {
	// Even absent authenticated identity and malformed, large, binary bytes
	// reach the original next chain untouched when the real wrapper is off.
	payload := append([]byte("\x00\xffnot-json"), bytes.Repeat([]byte{'x'}, (1<<20)+7)...)
	probe := &scopedChatReadProbe{reader: bytes.NewReader(payload)}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Body = probe
	router := gin.New()
	var reached int
	router.POST("/v1/chat/completions", ScopedChatReservationIngress(), func(c *gin.Context) {
		reached++
		require.Same(t, request, c.Request)
		require.Same(t, probe, c.Request.Body)
		require.Zero(t, probe.reads)
		require.Empty(t, c.Keys)
		got, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.Equal(t, payload, got)
		c.Status(http.StatusNoContent)
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, http.StatusNoContent, w.Code)
	require.Equal(t, 1, reached)
	require.Zero(t, probe.closes)
}

func TestScopedChatArmedLegacyAndGlobalKeepOriginalBody(t *testing.T) {
	for _, tc := range []struct{ name, targets, mode string }{
		{"different owner", "8:chat", "off"}, {"different endpoint", "7:responses", "off"},
		{"no targets", "", "off"}, {"global observe", "7:chat", "observe"}, {"global enforce", "7:chat", "enforce"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedChatFixturePolicy(t, tc.targets, tc.mode, `[{"enabled":true}]`)
			payload := "not-json/" + strings.Repeat("x", (1<<20)+1)
			probe := &scopedChatReadProbe{reader: strings.NewReader(payload)}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			request.Body = probe
			router := gin.New()
			reached := 0
			router.POST("/v1/chat/completions", scopedChatFixtureAuth, scopedChatReservationIngress(true), func(c *gin.Context) {
				reached++
				require.Zero(t, probe.reads)
				require.Same(t, probe, c.Request.Body)
				_, selected, err := service.PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
				require.NoError(t, err)
				require.False(t, selected)
				got, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Equal(t, payload, string(got))
				c.Status(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			require.Equal(t, http.StatusNoContent, w.Code)
			require.Equal(t, 1, reached)
			require.Zero(t, probe.closes)
		})
	}
}

func TestScopedChatSelectedStopsBeforeRoutingAndCleansStorage(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"valid still closed", scopedChatFixtureBody, http.StatusServiceUnavailable},
		{"missing output", `{"model":"gpt-4.1","messages":[{"role":"user","content":"secret-customer-text"}]}`, http.StatusBadRequest},
		{"duplicate model", `{"model":"gpt-4.1","model":"secret-customer-text","messages":[],"max_tokens":8}`, http.StatusBadRequest},
		{"media", `{"model":"gpt-4.1","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://invalid.example/secret-customer-text"}}]}],"max_tokens":8}`, http.StatusBadRequest},
		{"tool", `{"model":"gpt-4.1","messages":[{"role":"user","content":"secret-customer-text"}],"max_tokens":8,"tools":[]}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedChatFixturePolicy(t, "7:chat", "off", `[]`)
			probe := &scopedChatReadProbe{reader: strings.NewReader(tc.body)}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			request.Body = probe
			router := gin.New()
			router.Use(BodyStorageCleanup())
			reached := 0
			var stored common.BodyStorage
			router.Use(func(c *gin.Context) {
				c.Next()
				v, _ := c.Get(common.KeyBodyStorage)
				stored, _ = v.(common.BodyStorage)
			})
			router.POST("/v1/chat/completions", scopedChatFixtureAuth, scopedChatReservationIngress(true), func(c *gin.Context) { reached++; c.Status(http.StatusOK) })
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			require.Equal(t, tc.status, w.Code)
			require.Zero(t, reached)
			require.Equal(t, 1, probe.closes)
			require.NotNil(t, stored)
			_, err := stored.Bytes()
			require.ErrorIs(t, err, common.ErrStorageClosed)
			require.NotContains(t, w.Body.String(), "secret-customer-text")
			require.NotContains(t, w.Body.String(), "invalid.example")
		})
	}
}

func TestScopedChatSelectedGzipBudgetUsesDecodedBytes(t *testing.T) {
	scopedChatFixturePolicy(t, "7:chat", "off", `[]`)
	var encoded bytes.Buffer
	writer := gzip.NewWriter(&encoded)
	_, err := io.WriteString(writer, strings.Repeat("x", service.MaxScopedTextIngressBytes+2))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(encoded.Bytes()))
	request.Header.Set("Content-Encoding", "gzip")
	require.Less(t, request.ContentLength, int64(service.MaxScopedTextIngressBytes))
	router := gin.New()
	router.Use(DecompressRequestMiddleware(), BodyStorageCleanup())
	reached := 0
	router.POST("/v1/chat/completions", scopedChatFixtureAuth, scopedChatReservationIngress(true), func(c *gin.Context) { reached++ })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	require.Zero(t, reached)
}

func TestScopedChatAuthRateAndPluginRefusalDoNotReadOrFallThrough(t *testing.T) {
	for _, tc := range []struct {
		name    string
		before  gin.HandlerFunc
		plugins string
		status  int
	}{
		{"auth denies", func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }, `[]`, http.StatusUnauthorized},
		{"rate denies", func(c *gin.Context) { scopedChatFixtureAuthIdentity(c); c.AbortWithStatus(http.StatusTooManyRequests) }, `[]`, http.StatusTooManyRequests},
		{"identity absent", func(c *gin.Context) { c.Next() }, `[]`, http.StatusServiceUnavailable},
		{"enabled plugin", scopedChatFixtureAuth, `[{"enabled":true,"groups":["elsewhere"],"plugin":"unresolved"}]`, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedChatFixturePolicy(t, "7:chat", "off", tc.plugins)
			probe := &scopedChatReadProbe{reader: strings.NewReader(scopedChatFixtureBody)}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			request.Body = probe
			router := gin.New()
			reached := 0
			router.POST("/v1/chat/completions", tc.before, scopedChatReservationIngress(true), func(c *gin.Context) { reached++ })
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			require.Equal(t, tc.status, w.Code)
			require.Zero(t, reached)
			require.Zero(t, probe.reads)
			require.Zero(t, probe.closes)
		})
	}
}

func scopedChatFixtureAuthIdentity(c *gin.Context) {
	common.SetContextKey(c, constant.ContextKeyUserId, 7)
	common.SetContextKey(c, constant.ContextKeyTokenId, 11)
}

func TestScopedChatClientCancellationRemainsDistinct(t *testing.T) {
	scopedChatFixturePolicy(t, "7:chat", "off", `[]`)
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx, cancel := context.WithCancel(request.Context())
	cancel()
	request = request.WithContext(ctx)
	probe := &scopedChatReadProbe{reader: strings.NewReader(scopedChatFixtureBody)}
	request.Body = probe
	router := gin.New()
	reached := 0
	router.POST("/v1/chat/completions", scopedChatFixtureAuth, scopedChatReservationIngress(true), func(c *gin.Context) { reached++ })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, statusClientClosedRequest, w.Code)
	require.Zero(t, reached)
	require.Zero(t, probe.reads)
	require.Empty(t, w.Body.String())
}

type scopedChatFailReader struct{ failure error }

func (r scopedChatFailReader) Read([]byte) (int, error) { return 0, r.failure }

func TestScopedChatSelectedReadFailureIsRedactedAndTerminal(t *testing.T) {
	scopedChatFixturePolicy(t, "7:chat", "off", `[]`)
	probe := &scopedChatReadProbe{reader: scopedChatFailReader{io.ErrUnexpectedEOF}}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Body = probe
	router := gin.New()
	router.Use(BodyStorageCleanup())
	reached := 0
	router.POST("/v1/chat/completions", scopedChatFixtureAuth, scopedChatReservationIngress(true), func(c *gin.Context) { reached++ })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Zero(t, reached)
	require.Equal(t, 1, probe.closes)
	require.Contains(t, w.Body.String(), "scoped_text_ingress_unreadable")
	require.NotContains(t, w.Body.String(), io.ErrUnexpectedEOF.Error())
}

func TestScopedChatExistingCorruptDecisionCannotFallBack(t *testing.T) {
	scopedChatFixturePolicy(t, "7:chat", "off", `[]`)
	probe := &scopedChatReadProbe{reader: strings.NewReader(scopedChatFixtureBody)}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Body = probe
	router := gin.New()
	reached := 0
	router.POST("/v1/chat/completions", scopedChatFixtureAuth, func(c *gin.Context) {
		// Synthetic corruption of the existing service-private Gin marker.
		// This is not an arm signal and is never read by the dormant wrapper.
		c.Set("service.text_output_reservation_ingress", "corrupt")
		c.Next()
	}, scopedChatReservationIngress(true), func(c *gin.Context) { reached++ })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Zero(t, reached)
	require.Zero(t, probe.reads)
	require.Zero(t, probe.closes)
}
