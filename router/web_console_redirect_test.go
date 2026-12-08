package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanvasConsoleCompatibilityRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := common.GlobalWebRateLimitEnable
	common.GlobalWebRateLimitEnable = false
	t.Cleanup(func() { common.GlobalWebRateLimitEnable = previous })
	engine := gin.New()
	SetWebRouter(engine, WebAssets{IndexPage: []byte("synthetic SPA shell")}, func(c *gin.Context) {
		if c.Request.Header.Get("X-QA-Plugin") == "console" && c.Request.URL.Path == "/console" {
			c.String(http.StatusOK, "plugin response")
			c.Abort()
		}
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	transport := &http.Transport{Proxy: nil}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, path := range []string{"/console", "/console/", "/console?source=canvas&tab=usage&tab=recent", "/console/?next=https%3A%2F%2Foutside.example%2F&note=%0D%0AX-Injected%3Ayes"} {
			t.Run(method+"_"+path, func(t *testing.T) {
				req, err := http.NewRequest(method, server.URL+path, nil)
				require.NoError(t, err)
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assert.Equal(t, http.StatusFound, res.StatusCode)
				location, err := url.Parse(res.Header.Get("Location"))
				require.NoError(t, err)
				assert.Equal(t, "/dashboard/overview", location.Path)
				assert.Empty(t, location.Host)
				assert.Empty(t, location.Scheme)
				assert.Equal(t, req.URL.Query(), location.Query())
				assert.Contains(t, res.Header.Get("Cache-Control"), "no-store")
				assert.Empty(t, res.Header.Get("X-Injected"))
				assert.NotContains(t, res.Header.Get("Location"), "\r")
				assert.NotContains(t, res.Header.Get("Location"), "\n")
				if method == http.MethodHead {
					body, err := io.ReadAll(res.Body)
					require.NoError(t, err)
					assert.Empty(t, body)
				}
			})
		}
	}
	for _, test := range []struct{ method, path, plugin, want string }{
		{http.MethodGet, "/console/models", "", "synthetic SPA shell"},
		{http.MethodGet, "/console-other", "", "synthetic SPA shell"},
		{http.MethodPost, "/console", "", "synthetic SPA shell"},
		{http.MethodGet, "/console", "console", "plugin response"},
	} {
		t.Run("unchanged_"+test.method+"_"+test.path+"_"+test.plugin, func(t *testing.T) {
			req, err := http.NewRequest(test.method, server.URL+test.path, nil)
			require.NoError(t, err)
			req.Header.Set("X-QA-Plugin", test.plugin)
			res, err := client.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, res.StatusCode)
			assert.Empty(t, res.Header.Get("Location"))
			assert.Equal(t, test.want, strings.TrimSpace(string(body)))
		})
	}
	t.Run("disabled_frontend", func(t *testing.T) {
		disabled := gin.New()
		SetWebRouter(disabled, WebAssets{Disabled: true}, func(c *gin.Context) { c.Next() })
		for _, path := range []string{"/console", "/console/"} {
			recorder := httptest.NewRecorder()
			disabled.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			assert.Equal(t, http.StatusNotFound, recorder.Code)
			assert.Empty(t, recorder.Header().Get("Location"))
		}
	})
}
