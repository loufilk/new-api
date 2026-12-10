package canvaslink

import (
	"crypto/sha256"
	"net/url"
	"strconv"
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
		{name: "short secret", change: map[string]string{"CANVAS_LINK_SECRET": strings.Repeat("s", 31)}, wantErr: "shared secret"},
		{name: "short rotation secret", change: map[string]string{"CANVAS_LINK_SECRET": testSecret + ",short"}, wantErr: "shared secret"},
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
		Enabled:          true,
		SiteURL:          testSiteURL,
		AllowedGroups:    []string{"vip", "default"},
		CanvasGroups:     []string{},
		TokenName:        "Canvas Studio",
		CodeTTLSeconds:   60,
		TextTokenEnabled: true,
		TextTokenName:    "万川画布·文本",
		TextModels:       []string{"claude-opus-5-5", "gpt-6.2-sol", "gemini-4-argon", "deepseek-v4-pro"},
		secretDigests:    [][sha256.Size]byte{sha256.Sum256([]byte(testSecret)), sha256.Sum256([]byte(testNextSecret))},
		redirectURLs:     map[string]*url.URL{testRedirectURI: redirectURL},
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

func TestTextTokenConfigValidation(t *testing.T) {
	tooMany := make([]string, maxTextModels+1)
	for i := range tooMany {
		tooMany[i] = "model-" + strings.Repeat("x", i+1)
	}
	tests := []struct {
		name       string
		change     func(cfg *Config)
		wantErr    string
		wantModels []string
		wantName   string
	}{
		{name: "trims and dedupes models", change: func(cfg *Config) { cfg.TextModels = []string{" a ", "b", "a", "", "  "} }, wantModels: []string{"a", "b"}},
		{name: "empty name uses default", change: func(cfg *Config) { cfg.TextTokenName = "  " }, wantName: defaultTextTokenName},
		{name: "empty list while enabled", change: func(cfg *Config) { cfg.TextModels = []string{" ", ""} }, wantErr: "text_models must not be empty"},
		{name: "empty list while disabled", change: func(cfg *Config) { cfg.TextTokenEnabled, cfg.TextModels = false, nil }, wantModels: []string{}},
		{name: "too many models", change: func(cfg *Config) { cfg.TextModels = tooMany }, wantErr: "must not exceed 50 entries"},
		{name: "fifty models", change: func(cfg *Config) { cfg.TextModels = tooMany[:maxTextModels] }, wantModels: tooMany[:maxTextModels]},
		{name: "comma in model", change: func(cfg *Config) { cfg.TextModels = []string{"a,b"} }, wantErr: "commas or line breaks"},
		{name: "line break in model", change: func(cfg *Config) { cfg.TextModels = []string{"a\rb"} }, wantErr: "commas or line breaks"},
		{name: "oversized model", change: func(cfg *Config) { cfg.TextModels = []string{strings.Repeat("m", 129)} }, wantErr: "128 bytes"},
		{name: "name equals canvas token name", change: func(cfg *Config) { cfg.TextTokenName = " Canvas Studio " }, wantErr: "must differ from token_name"},
		{name: "long name", change: func(cfg *Config) { cfg.TextTokenName = strings.Repeat("文", 51) }, wantErr: "text_token_name must not exceed 50"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := Config{TokenName: defaultTokenName, TextTokenEnabled: true, TextModels: defaultTextModels()}
			test.change(&cfg)
			err := cfg.normalize(nil)
			if test.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), test.wantErr)
				return
			}
			require.NoError(t, err)
			if test.wantModels != nil {
				assert.Equal(t, test.wantModels, cfg.TextModels)
			}
			if test.wantName != "" {
				assert.Equal(t, test.wantName, cfg.TextTokenName)
			}
		})
	}
}

func TestStoredConfigTextTokenCompatibility(t *testing.T) {
	// A version 1 record saved before the text token existed.
	legacy := `{"version":1,"enabled":true,"site_url":"https://canvas.example","redirect_uris":["https://canvas.example/api/auth/callback"],` +
		`"allowed_groups":[],"token_name":"万川画布","code_ttl_seconds":60,"secret_digests":[]}`
	cfg, err := decodeConfig(legacy)
	require.NoError(t, err)
	assert.True(t, cfg.TextTokenEnabled, "the text token defaults to on for existing configurations")
	assert.Equal(t, defaultTextTokenName, cfg.TextTokenName)
	assert.Equal(t, defaultTextModels(), cfg.TextModels)
	assert.Equal(t, "万川画布", cfg.TokenName)

	cfg.TextTokenEnabled, cfg.TextTokenName, cfg.TextModels = false, "文本", []string{"m1", "m2"}
	raw, err := encodeConfig(cfg)
	require.NoError(t, err)
	assert.Contains(t, raw, `"version":1`, "the record stays readable by binaries without the text token")
	reloaded, err := decodeConfig(raw)
	require.NoError(t, err)
	assert.False(t, reloaded.TextTokenEnabled)
	assert.Equal(t, "文本", reloaded.TextTokenName)
	assert.Equal(t, []string{"m1", "m2"}, reloaded.TextModels)
}

func TestStoredCanvasGroups(t *testing.T) {
	cfg, err := decodeConfig(`{"version":1}`)
	require.NoError(t, err)
	assert.Empty(t, cfg.CanvasGroups)
	raw, err := encodeConfig(cfg)
	require.NoError(t, err)
	assert.NotContains(t, raw, "canvas_groups")
	cfg.CanvasGroups = []string{" video ", "video", "studio"}
	require.NoError(t, cfg.normalize(nil))
	raw, err = encodeConfig(cfg)
	require.NoError(t, err)
	cfg, err = decodeConfig(raw)
	require.NoError(t, err)
	assert.Equal(t, []string{"video", "studio"}, cfg.CanvasGroups)
}

func TestCanvasGroupValidation(t *testing.T) {
	var many []string
	for i := range 21 {
		many = append(many, strconv.Itoa(i))
	}
	for _, tc := range []struct {
		name   string
		groups []string
	}{
		{"auto", []string{" auto "}}, {"all", []string{"all"}}, {"empty", []string{" "}},
		{"oversized", []string{strings.Repeat("界", 43)}}, {"too many", many},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{CanvasGroups: tc.groups}
			require.Error(t, cfg.normalize(nil))
		})
	}
}

func TestStoredGroupsFollowRename(t *testing.T) {
	cfg := Config{AllowedGroups: []string{"vip", "default"}, CanvasGroups: []string{"video", "studio"}, TextTokenEnabled: true, TextModels: defaultTextModels()}
	require.NoError(t, cfg.normalize(nil))
	raw, err := encodeConfig(cfg)
	require.NoError(t, err)

	renamed, err := renameStoredGroups(raw, map[string]string{"vip": "pro", "video": "film"})
	require.NoError(t, err)
	cfg, err = decodeConfig(renamed)
	require.NoError(t, err)
	assert.Equal(t, []string{"pro", "default"}, cfg.AllowedGroups)
	assert.Equal(t, []string{"film", "studio"}, cfg.CanvasGroups)

	// A group name may be longer than this record accepts. Storing it would
	// leave a record no node can decode, so the rename has to fail instead.
	_, err = renameStoredGroups(raw, map[string]string{"video": strings.Repeat("界", 43)})
	require.Error(t, err)

	for name, stored := range map[string]string{"no renamed group": raw, "undecodable record": `{"version":2}`} {
		t.Run(name, func(t *testing.T) {
			unchanged, err := renameStoredGroups(stored, map[string]string{"other": "another"})
			require.NoError(t, err)
			assert.Equal(t, stored, unchanged)
		})
	}
}
