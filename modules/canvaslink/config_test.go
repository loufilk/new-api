package canvaslink

import (
	"crypto/sha256"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigFailsClosedWhenEnabled(t *testing.T) {
	tests := []struct {
		name    string
		change  map[string]string
		wantErr string
	}{
		{name: "missing secret", change: map[string]string{"CANVAS_LINK_SECRET": ""}, wantErr: "secret"},
		{name: "short secret", change: map[string]string{"CANVAS_LINK_SECRET": strings.Repeat("s", 31)}, wantErr: "at least 32 bytes"},
		{name: "short rotation secret", change: map[string]string{"CANVAS_LINK_SECRET": testSecret + ",short"}, wantErr: "at least 32 bytes"},
		{name: "three secrets", change: map[string]string{"CANVAS_LINK_SECRET": strings.Join([]string{testSecret, testNextSecret, testSecret + "x"}, ",")}, wantErr: "at most 2"},

		{name: "relative redirect", change: map[string]string{"CANVAS_LINK_REDIRECT_URIS": "/api/auth/callback"}, wantErr: "https"},
		{name: "redirect with fragment", change: map[string]string{"CANVAS_LINK_REDIRECT_URIS": testRedirectURI + "#x"}, wantErr: "without credentials or fragment"},
		{name: "missing site", change: map[string]string{"CANVAS_LINK_SITE_URL": ""}, wantErr: "site_url"},
		{name: "ttl out of range", change: map[string]string{"CANVAS_LINK_CODE_TTL_SECONDS": "3600"}, wantErr: "code_ttl_seconds"},
		{name: "long token name", change: map[string]string{"CANVAS_LINK_TOKEN_NAME": strings.Repeat("n", 51)}, wantErr: "token_name"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := enabledEnv()
			for key, value := range test.change {
				env[key] = value
			}
			for _, key := range []string{"CANVAS_LINK_ENABLED", "CANVAS_LINK_SECRET", "CANVAS_LINK_REDIRECT_URIS", "CANVAS_LINK_SITE_URL", "CANVAS_LINK_ALLOWED_GROUPS", "CANVAS_LINK_TOKEN_NAME", "CANVAS_LINK_CODE_TTL_SECONDS"} {
				t.Setenv(key, env[key])
			}
			_, err := LoadConfig()
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.wantErr)
			assert.NotContains(t, err.Error(), testSecret, "configuration errors must not echo the secret")
		})
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("CANVAS_LINK_ENABLED", "")
	cfg, err := LoadConfig()
	require.NoError(t, err)
	assert.False(t, cfg.Enabled, "the module is disabled unless explicitly enabled")

	for key, value := range enabledEnv() {
		t.Setenv(key, value)
	}
	t.Setenv("CANVAS_LINK_ALLOWED_GROUPS", " vip , default ")
	t.Setenv("CANVAS_LINK_TOKEN_NAME", "")
	t.Setenv("CANVAS_LINK_CODE_TTL_SECONDS", "")
	cfg, err = LoadConfig()
	require.NoError(t, err)
	redirectURL, err := url.Parse(testRedirectURI)
	require.NoError(t, err)
	assert.Equal(t, Config{
		Enabled:        true,
		SiteURL:        testSiteURL,
		AllowedGroups:  []string{"vip", "default"},
		TokenName:      "Canvas Studio",
		CodeTTLSeconds: 60,
		secretDigests:  [][sha256.Size]byte{sha256.Sum256([]byte(testSecret)), sha256.Sum256([]byte(testNextSecret))},
		redirectURLs:   map[string]*url.URL{testRedirectURI: redirectURL},
	}, cfg)
}

func TestConfigDefaultsCallbackAndRejectsInsecureURLs(t *testing.T) {
	for key, value := range enabledEnv() {
		t.Setenv(key, value)
	}
	t.Setenv("CANVAS_LINK_REDIRECT_URIS", "")
	cfg, err := LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, []string{testSiteURL + "/api/auth/callback"}, cfg.redirects())
	for _, raw := range []string{"http://canvas.example", "https://user:password@canvas.example", "//canvas.example", "https://canvas.example/#fragment"} {
		_, err := parseAbsoluteHTTPURL(raw)
		assert.Error(t, err, raw)
	}
	for _, raw := range []string{"https://canvas.example", "http://127.0.0.1:3000", "http://localhost:3000"} {
		_, err := parseAbsoluteHTTPURL(raw)
		assert.NoError(t, err, raw)
	}
}

func TestStoredConfigOnlyKeepsSecretDigests(t *testing.T) {
	for key, value := range enabledEnv() {
		t.Setenv(key, value)
	}
	cfg, err := LoadConfig()
	require.NoError(t, err)
	raw, err := encodeConfig(cfg)
	require.NoError(t, err)
	assert.NotContains(t, raw, testSecret)
	assert.NotContains(t, raw, testNextSecret)
	reloaded, err := decodeConfig(raw)
	require.NoError(t, err)
	assert.True(t, reloaded.secretMatches(testSecret))
	assert.True(t, reloaded.secretMatches(testNextSecret))
	view, err := common.Marshal(viewConfig(reloaded, "database", nil))
	require.NoError(t, err)
	assert.NotContains(t, string(view), "secret_digests")
	assert.NotContains(t, string(view), hashCode(testSecret))
}
