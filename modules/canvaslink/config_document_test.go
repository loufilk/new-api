package canvaslink

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const opaqueTop = `{"big":9007199254740993,"list":[{"same":0},{"same":1}],"off":false,"nil":null}`
const opaqueText = `[{"v":"private-extension-marker","fraction":1.2300e+30},true,[]]`

func v1Extended(groups string) string {
	raw := strings.Replace(v1CanvasOption(groups), `"text_token":{`, `"text_token":{"x.opaque":`+opaqueText+`,`, 1)
	return strings.TrimSuffix(raw, "}") + `,"x.opaque":` + opaqueTop + `,"x.null":null}`
}

func checkV1Extensions(t *testing.T, raw, groups string) {
	t.Helper()
	checkV1Policy(t, raw, groups)
	var doc, text map[string]common.RawMessage
	require.NoError(t, common.UnmarshalJsonStr(raw, &doc))
	require.NoError(t, common.Unmarshal(doc["text_token"], &text))
	// Do not compare opaque numbers via float64 or dump the row on failure.
	require.True(t, string(doc["x.opaque"]) == opaqueTop && string(doc["x.null"]) == "null")
	require.True(t, string(text["x.opaque"]) == opaqueText)
}

func TestCanvasV1ExtensionOverlay(t *testing.T) {
	for _, groups := range []string{"", "[]", `["studio-z","studio-a"]`} {
		prior := v1Extended(groups)
		cfg, err := decodeConfig(prior)
		require.NoError(t, err)
		cfg.TokenName, cfg.TextTokenName = "Edited", "Edited text"
		next, err := encodeConfig(cfg)
		require.NoError(t, err)
		plain, err := preserveCanvasExtensions(v1CanvasOption(groups), next)
		require.NoError(t, err)
		require.True(t, plain == next)
		saved, err := preserveCanvasExtensions(prior, next)
		require.NoError(t, err)
		checkV1Extensions(t, saved, groups)
		reloaded, err := decodeConfig(saved)
		require.NoError(t, err)
		require.Equal(t, "Edited", reloaded.TokenName)
		require.Equal(t, "Edited text", reloaded.TextTokenName)
		require.True(t, reloaded.secretMatches(testSecret))
	}
	// Nested-only data must not take the unextended fast path.
	nested := strings.Replace(v1CanvasOption(""), `"text_token":{`, `"text_token":{"x.solo":true,`, 1)
	preserved, err := preserveCanvasExtensions(nested, v1CanvasOption(""))
	require.NoError(t, err)
	require.True(t, strings.Contains(preserved, `"x.solo":true`))
	// Historical no-text-token V1 and the empty secret slot are both valid.
	before := `{"version":1,"secret_digests":null,"x.future":false}`
	cfg, err := decodeConfig(before)
	require.NoError(t, err)
	next, err := encodeConfig(cfg)
	require.NoError(t, err)
	after, err := preserveCanvasExtensions(before, next)
	require.NoError(t, err)
	require.True(t, strings.Contains(after, `"x.future":false`))
}

func TestCanvasV1AmbiguousExtensions(t *testing.T) {
	base := v1CanvasOption("")
	for _, tt := range []struct{ name, from, to string }{
		{"duplicate known", `"version":1`, `"version":1,"version":1`},
		{"escaped name", `"version":1`, `"version":1,"vers\u0069on":1`},
		{"alias", `"token_name"`, `"Token_Name"`},
		{"nested alias", `"models"`, `"Models"`},
		{"nested duplicate", `"models":`, `"models":[],"models":`},
		{"opaque duplicate", `"version":`, `"x":[{"k":1,"\u006b":0}],"version":`},
		{"inside text extension", `"models":`, `"x":{"k":true,"k":false},"models":`},
		{"missing text field", `"name":"Text",`, ""},
		{"null text", `{"enabled":true,"name":"Text","models":["demo"]}`, "null"},
		{"null list item", `["demo"]`, `["demo",null]`},
		{"null allowlist", `["default"]`, "null"},
		{"trailing document", `"version":1`, `"version":1} {"version":1`},
		{"invalid UTF8", `"version":`, "\"\xff\":0,\"version\":"},
		{"depth limit", `"version":`, `"x":` + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33) + `,"version":`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			edited := strings.Replace(base, tt.from, tt.to, 1)
			require.True(t, edited != base)
			got, err := preserveCanvasExtensions(edited, base)
			require.ErrorIs(t, err, errCanvasDocument)
			require.True(t, got == "")
		})
	}
	for _, pair := range [][2]string{{"", "[]"}, {"[]", ""}, {`["a"]`, `["b"]`}} {
		_, err := preserveCanvasExtensions(v1CanvasOption(pair[0]), v1CanvasOption(pair[1]))
		require.ErrorIs(t, err, errCanvasDocument)
	}
}

func TestCanvasV1EditDocument(t *testing.T) {
	for _, tt := range []struct {
		raw string
		ok  bool
	}{
		{`{}`, true}, {`{"remove_previous_secret":true,"text_models":["one"]}`, true},
		{`{"extra":[{"a":1},{"a":2}]}`, true},
		{`{"token_name":"a","token_name":"b"}`, false},
		{`{"extra":[{"k":1,"\u006b":2}]}`, false},
		{`{"Token_Name":"a"}`, false},
		{`{}{}`, false}, {`[]`, false}, {`null`, false},
	} {
		var request updateConfigRequest
		require.Equal(t, tt.ok, decodeCanvasEdit(strings.NewReader(tt.raw), &request))
	}
}

func TestCanvasV1ExtensionWritesPostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	original := v1Extended("[]")
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, original))
	h := &handler{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPut, v1AdminPath, nil)
	stale, expected, err := h.configForWrite(c)
	require.NoError(t, err)
	require.True(t, expected != nil && *expected == original)
	// Only an opaque field changes. A stale write must not replace even that.
	newer := strings.Replace(original, `"x.null":null`, `"x.null":true`, 1)
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &original, newer))
	require.ErrorIs(t, saveConfig(c, stale, expected), model.ErrOptionChanged)
	require.True(t, v1StoredValue(t, f) == newer)
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &newer, original))

	var current string
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodPut, v1AdminPath, `{"token_name":"New","text_token_name":"New text","x.opaque":false}`},
		{http.MethodPost, v1AdminPath + "/rotate-secret", `{"keep_previous":true}`},
		{http.MethodPut, v1AdminPath, `{"remove_previous_secret":true}`},
		{http.MethodGet, v1AdminPath, ""},
	} {
		r := f.dashboardRequest(tt.method, tt.path, tt.body)
		require.Equal(t, http.StatusOK, r.Code)
		require.Contains(t, r.Header().Get("Cache-Control"), "no-store")
		require.False(t, strings.Contains(r.Body.String(), "x.opaque") || strings.Contains(r.Body.String(), "private-extension-marker"))
		raw := v1StoredValue(t, f)
		checkV1Extensions(t, raw, "[]")
		cfg, err := decodeConfig(raw)
		require.NoError(t, err)
		require.Equal(t, "New", cfg.TokenName)
		require.Equal(t, "New text", cfg.TextTokenName)
		if tt.method == http.MethodPost {
			var result struct {
				Data struct {
					Secret string `json:"secret"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(r.Body.Bytes(), &result))
			current = result.Data.Secret
			require.True(t, len(current) > 0 && cfg.secretMatches(testSecret))
		} else if current != "" {
			require.False(t, cfg.secretMatches(testSecret) || strings.Contains(r.Body.String(), current))
		}
		if current != "" {
			require.True(t, cfg.secretMatches(current) && !strings.Contains(raw, current))
		}
	}
	audit, err := common.Marshal(f.auditActions())
	require.NoError(t, err)
	for _, marker := range []string{"x.opaque", "private-extension-marker", current, hashCode(current), testSecret, hashCode(testSecret)} {
		require.False(t, strings.Contains(string(audit), marker))
	}
}

func TestCanvasV1AmbiguousAdminWritesPostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	valid := v1Extended("")
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, valid))
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodPut, v1AdminPath, `{"token_name":"one","token_name":"two"}`},
		{http.MethodPost, v1AdminPath + "/rotate-secret", `{"keep_previous":true,"keep_previous":false}`},
	} {
		r := f.dashboardRequest(tt.method, tt.path, tt.body)
		require.Equal(t, http.StatusBadRequest, r.Code)
		require.True(t, v1StoredValue(t, f) == valid)
	}
	broken := strings.Replace(valid, `"fraction":`, `"fraction":0,"fraction":`, 1)
	require.True(t, broken != valid)
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &valid, broken))
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodPut, v1AdminPath, `{"token_name":"Edited"}`},
		{http.MethodPost, v1AdminPath + "/rotate-secret", `{}`},
		{http.MethodPut, v1AdminPath, `{"remove_previous_secret":true}`},
	} {
		r := f.dashboardRequest(tt.method, tt.path, tt.body)
		require.Equal(t, http.StatusConflict, r.Code)
		require.Contains(t, r.Header().Get("Cache-Control"), "no-store")
		var result contractResponse
		require.NoError(t, common.Unmarshal(r.Body.Bytes(), &result))
		require.Equal(t, "CANVAS_LINK_CONFIG_REVIEW_REQUIRED", result.Code)
		require.True(t, v1StoredValue(t, f) == broken)
		for _, marker := range []string{"fraction", "x.opaque", "private-extension-marker", testSecret, hashCode(testSecret)} {
			require.False(t, strings.Contains(r.Body.String(), marker))
		}
	}
}

func TestCanvasEditOptionalListShape(t *testing.T) {
	for _, field := range []struct {
		name  string
		value func(updateConfigRequest) *[]string
	}{
		{"redirect_uris", func(r updateConfigRequest) *[]string { return r.RedirectURIs }},
		{"allowed_groups", func(r updateConfigRequest) *[]string { return r.AllowedGroups }},
		{"text_models", func(r updateConfigRequest) *[]string { return r.TextModels }},
	} {
		t.Run(field.name, func(t *testing.T) {
			for _, raw := range []string{"", "null", "[]", `[" a ","a",""]`} {
				body := "{}"
				if raw != "" {
					body = `{"` + field.name + `":` + raw + `}`
				}
				var req updateConfigRequest
				require.True(t, decodeCanvasEdit(strings.NewReader(body), &req))
				list := field.value(req)
				switch raw {
				case "", "null":
					require.Nil(t, list)
				case "[]":
					require.NotNil(t, list)
					require.Equal(t, []string{}, *list)
				default:
					require.NotNil(t, list)
					require.Equal(t, []string{"a"}, cleanList(*list))
				}
			}
			for _, raw := range []string{`[null]`, `["ok",null]`, `[false]`, `[1]`, `[{}]`, `[[]]`, `{}`, `"x"`} {
				var req updateConfigRequest
				require.False(t, decodeCanvasEdit(strings.NewReader(`{"`+field.name+`":`+raw+`}`), &req))
			}
		})
	}
	var req updateConfigRequest
	require.True(t, decodeCanvasEdit(strings.NewReader(`{"other":{"text_models":[null]}}`), &req))
}

func TestCanvasEditRejectedListsDoNotWritePostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	bad := []string{
		`{"redirect_uris":[null]}`,
		`{"allowed_groups":["default",null],"remove_previous_secret":true}`,
		`{"text_models":[null],"text_token_enabled":false}`,
	}
	original := v1Extended("")
	for _, exists := range []bool{false, true} {
		if exists {
			require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, original))
		}
		for _, body := range bad {
			r := f.dashboardRequest(http.MethodPut, v1AdminPath, body)
			require.Equal(t, http.StatusBadRequest, r.Code)
			var payload contractResponse
			require.NoError(t, common.Unmarshal(r.Body.Bytes(), &payload))
			require.Equal(t, "CANVAS_LINK_INVALID_CONFIG", payload.Code)
			if exists {
				require.True(t, v1StoredValue(t, f) == original)
			} else {
				var count int64
				require.NoError(t, f.db.Model(&model.Option{}).Where("key = ?", configOptionKey).Count(&count).Error)
				require.Zero(t, count)
			}
		}
	}
	for _, row := range f.auditActions() {
		require.False(t, row.Success && strings.HasPrefix(row.Action, "canvas_link."))
	}
}

func TestCanvasAdminValidationCode(t *testing.T) {
	cfg, err := decodeConfig(v1CanvasOption(`["studio"]`))
	require.NoError(t, err)
	for _, enabled := range []bool{true, false} {
		cfg.Enabled = enabled
		view := viewConfig(cfg, "database", nil)
		require.Equal(t, "CANVAS_LINK_LEGACY_GROUPS", view.ValidationCode)
		view = viewConfig(cfg, "database", errors.New("private-marker"))
		require.Equal(t, "CANVAS_LINK_CONFIG_REVIEW_REQUIRED", view.ValidationCode)
		require.Equal(t, "Invalid canvas link configuration", view.ValidationError)
	}
	cfg.legacyCanvasGroups = nil
	require.Empty(t, viewConfig(cfg, "database", nil).ValidationCode)
}
