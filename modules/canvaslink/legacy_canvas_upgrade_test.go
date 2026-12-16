package canvaslink

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const v1AdminPath = "/api/option/canvas-link"

// An independent V1 wire fixture, never produced by the encoder under test.
// The previous writer omitted an empty array; [] is an extra reader case.
func v1CanvasOption(groups string) string {
	if groups != "" {
		groups = `,"canvas_groups":` + groups
	}
	return `{"version":1, "enabled":true,"site_url":"` + testSiteURL + `","redirect_uris":["` + testRedirectURI + `"],
      "allowed_groups":["default"],"token_name":"Original","code_ttl_seconds":60,
      "secret_digests":["` + hashCode(testSecret) + `"],"text_token":{"enabled":true,"name":"Text","models":["demo"]}` + groups + `}`
}

func v1StoredValue(t *testing.T, f *linkFixture) string {
	t.Helper()
	var row model.Option
	require.NoError(t, f.db.Where("key = ?", configOptionKey).First(&row).Error)
	return row.Value
}

// Read only the historical projection, not a second call to encodeConfig.
// Never print a settings row, secret, digest or rotation response on failure.
func checkV1Policy(t *testing.T, raw, groups string) {
	t.Helper()
	var v struct {
		Version int               `json:"version"`
		Allowed []string          `json:"allowed_groups"`
		Policy  common.RawMessage `json:"canvas_groups"`
		Text    struct {
			Models []string `json:"models"`
		} `json:"text_token"`
	}
	require.NoError(t, common.UnmarshalJsonStr(raw, &v))
	assert.Equal(t, 1, v.Version)
	assert.Equal(t, []string{"default"}, v.Allowed)
	assert.Equal(t, []string{"demo"}, v.Text.Models)
	if groups == "" {
		assert.Nil(t, v.Policy)
	} else {
		assert.JSONEq(t, groups, string(v.Policy))
	}
	assert.False(t, strings.Contains(raw, testSecret))
}

func TestCanvasV1StorageAndMembership(t *testing.T) {
	for _, groups := range []string{"", "[]", `["studio-z","studio-a"]`} {
		cfg, err := decodeConfig(v1CanvasOption(groups))
		require.NoError(t, err)
		assert.True(t, cfg.groupAllowed("default"))
		assert.False(t, cfg.groupAllowed("studio-z"), "a relay candidate is not an account allowlist")
		cfg.TokenName = "Edited"
		raw, err := encodeConfig(cfg)
		require.NoError(t, err)
		checkV1Policy(t, raw, groups)
	}
	for _, groups := range []string{`null`, `{}`, `[null]`, `[""]`, `["auto"]`, `["all"]`, `["a","a"]`, `[" a "]`,
		`["` + strings.Repeat("x", 129) + `"]`, `["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q","r","s","t","u"]`} {
		_, err := decodeConfig(v1CanvasOption(groups))
		require.Error(t, err)
		assert.False(t, strings.Contains(err.Error(), hashCode(testSecret)))
	}
}

func TestCanvasV1AdminRoundTripPostgres(t *testing.T) {
	for _, tt := range []struct{ name, groups, status string }{
		{"absent", "", "ready"}, {"explicit empty", "[]", "ready"}, {"legacy grant", `["studio-z","studio-a"]`, "incomplete"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newLinkFixture(t, enabledEnv())
			priorCode := f.issueCode()
			before, err := f.db.Migrator().GetTables()
			require.NoError(t, err)
			require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, v1CanvasOption(tt.groups)))
			require.Equal(t, http.StatusForbidden, f.dashboardRequest(http.MethodGet, v1AdminPath, "").Code)
			f.makeRoot()
			get := f.dashboardRequest(http.MethodGet, v1AdminPath, "")
			require.Equal(t, http.StatusOK, get.Code)
			assert.Contains(t, get.Header().Get("Cache-Control"), "no-store")
			assert.False(t, strings.Contains(get.Body.String(), hashCode(testSecret)))
			view := decodeConfigView(t, get)
			assert.Equal(t, tt.status, view.Status)
			assert.Equal(t, []string{"default"}, view.AllowedGroups)
			if tt.status == "incomplete" {
				assert.Equal(t, []string{"studio-z", "studio-a"}, view.CanvasGroups)
				assert.NotEmpty(t, view.ValidationError)
				for _, r := range []*httptest.ResponseRecorder{
					f.browserRequest(http.MethodGet, "/api/user/auth/canvas-link/config", ""),
					f.authorize(testRedirectURI, testState),
					f.exchange(testSecret, priorCode, testRedirectURI),
				} {
					require.Equal(t, http.StatusNotFound, r.Code)
					assert.Equal(t, "CANVAS_LINK_DISABLED", decodeContract(t, r).Code)
				}
				for _, entity := range []any{&model.Token{}, &Binding{}, &TextBinding{}} {
					var n int64
					require.NoError(t, f.db.Model(entity).Count(&n).Error)
					assert.Zero(t, n)
				}
				var unused int64
				require.NoError(t, f.db.Model(&Code{}).Where("used_at = ?", 0).Count(&unused).Error)
				assert.Equal(t, int64(1), unused)
				for _, body := range []string{`{"canvas_groups":[]}`, `{"canvas_groups":["other"]}`, `{"canvas_groups":null}`, `{"allowed_groups":[]}`} {
					require.Equal(t, http.StatusBadRequest, f.dashboardRequest(http.MethodPut, v1AdminPath, body).Code)
					assert.True(t, v1StoredValue(t, f) == v1CanvasOption(tt.groups))
				}
				require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"canvas_groups":["studio-z","studio-a"],"allowed_groups":["default"]}`).Code)
			} else {
				require.Equal(t, http.StatusBadRequest, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"canvas_groups":["new"]}`).Code)
				require.Equal(t, http.StatusOK, f.exchange(testSecret, priorCode, testRedirectURI).Code)
			}
			save := f.dashboardRequest(http.MethodPut, v1AdminPath, `{"token_name":"Edited"}`)
			require.Equal(t, http.StatusOK, save.Code)
			assert.Equal(t, tt.status, decodeConfigView(t, save).Status)
			checkV1Policy(t, v1StoredValue(t, f), tt.groups)
			rotation := f.dashboardRequest(http.MethodPost, v1AdminPath+"/rotate-secret", `{"keep_previous":true}`)
			require.Equal(t, http.StatusOK, rotation.Code)
			assert.Contains(t, rotation.Header().Get("Cache-Control"), "no-store")
			var result struct {
				Data struct {
					Secret string     `json:"secret"`
					Config configView `json:"config"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(rotation.Body.Bytes(), &result))
			current := result.Data.Secret
			require.NotEmpty(t, current)
			assert.Equal(t, tt.status, result.Data.Config.Status)
			stored := v1StoredValue(t, f)
			checkV1Policy(t, stored, tt.groups)
			cfg, err := decodeConfig(stored)
			require.NoError(t, err)
			assert.Equal(t, "Edited", cfg.TokenName)
			assert.True(t, cfg.secretMatches(current) && cfg.secretMatches(testSecret))
			retire := f.dashboardRequest(http.MethodPut, v1AdminPath, `{"remove_previous_secret":true}`)
			require.Equal(t, http.StatusOK, retire.Code)
			stored = v1StoredValue(t, f)
			checkV1Policy(t, stored, tt.groups)
			cfg, err = decodeConfig(stored)
			require.NoError(t, err)
			assert.True(t, cfg.secretMatches(current) && !cfg.secretMatches(testSecret))
			assert.False(t, strings.Contains(stored, current))
			audit, err := common.Marshal(f.auditActions())
			require.NoError(t, err)
			for _, redacted := range []string{retire.Body.String(), f.dashboardRequest(http.MethodGet, v1AdminPath, "").Body.String(), string(audit)} {
				for _, s := range []string{current, testSecret, hashCode(current), hashCode(testSecret)} {
					assert.False(t, strings.Contains(redacted, s))
				}
			}
			if tt.status == "incomplete" {
				require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"enabled":false}`).Code)
				require.Equal(t, http.StatusBadRequest, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"enabled":true}`).Code)
				assert.Equal(t, "disabled", decodeConfigView(t, f.dashboardRequest(http.MethodGet, v1AdminPath, "")).Status)
				checkV1Policy(t, v1StoredValue(t, f), tt.groups)
			} else {
				require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"allowed_groups":["other"]}`).Code)
				assert.Equal(t, http.StatusForbidden, f.authorize(testRedirectURI, testState).Code)
			}
			after, err := f.db.Migrator().GetTables()
			require.NoError(t, err)
			assert.ElementsMatch(t, before, after)
		})
	}
}

func TestCanvasV1SameKeyCASPostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	h := &handler{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPut, v1AdminPath, nil)
	_, missing, err := h.configForWrite(c)
	require.NoError(t, err)
	require.Nil(t, missing)
	first := v1CanvasOption(`["studio-a"]`)
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, first))
	old, expected, err := h.configForWrite(c)
	require.NoError(t, err)
	require.True(t, expected != nil && *expected == first)
	// Different process changes only the legacy list after this node's read.
	winner := v1CanvasOption(`["studio-z"]`)
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &first, winner))
	old.TokenName = "stale"
	err = saveConfig(c, old, expected)
	require.ErrorIs(t, err, model.ErrOptionChanged)
	respondConfigSaveError(c, err)
	assert.Equal(t, http.StatusConflict, c.Writer.Status())
	require.ErrorIs(t, saveConfig(c, old, missing), model.ErrOptionChanged)
	assert.True(t, v1StoredValue(t, f) == winner)
	// A new read sees the primary's list and preserves it through rotation.
	require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPost, v1AdminPath+"/rotate-secret", `{"keep_previous":false}`).Code)
	latest := v1StoredValue(t, f)
	checkV1Policy(t, latest, `["studio-z"]`)
	cfg, err := decodeConfig(latest)
	require.NoError(t, err)
	assert.False(t, cfg.secretMatches(testSecret))
	assert.Equal(t, 1, len(cfg.secretDigests))
	require.ErrorIs(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &winner, first), model.ErrOptionChanged)
	assert.True(t, v1StoredValue(t, f) == latest)
}

func TestCanvasV1InvalidRecordIsNotRewrittenPostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	raw := v1CanvasOption("null")
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, raw))
	require.Equal(t, http.StatusInternalServerError, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"token_name":"edit"}`).Code)
	require.Equal(t, http.StatusInternalServerError, f.dashboardRequest(http.MethodPost, v1AdminPath+"/rotate-secret", "{}").Code)
	assert.Equal(t, http.StatusNotFound, f.authorize(testRedirectURI, testState).Code)
	assert.True(t, v1StoredValue(t, f) == raw)
}

func TestCanvasV1FirstSavePostgres(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	f.makeRoot()
	view := decodeConfigView(t, f.dashboardRequest(http.MethodGet, v1AdminPath, ""))
	require.Equal(t, "default", view.ConfigurationSource)
	require.Equal(t, http.StatusBadRequest, f.dashboardRequest(http.MethodPut, v1AdminPath, `{"canvas_groups":["not-supported"]}`).Code)
	var count int64
	require.NoError(t, f.db.Model(&model.Option{}).Where("key = ?", configOptionKey).Count(&count).Error)
	assert.Zero(t, count)
	saved := f.dashboardRequest(http.MethodPut, v1AdminPath, `{"allowed_groups":["default"]}`)
	require.Equal(t, http.StatusOK, saved.Code)
	assert.Equal(t, "database", decodeConfigView(t, saved).ConfigurationSource)
	var v map[string]common.RawMessage
	require.NoError(t, common.UnmarshalJsonStr(v1StoredValue(t, f), &v))
	_, present := v["canvas_groups"]
	assert.False(t, present)
	assert.JSONEq(t, `["default"]`, string(v["allowed_groups"]))
}

func legacyV1NameFixture() string {
	return `{"version":1,"enabled":true,"site_url":"` + testSiteURL + `","redirect_uris":["` + testRedirectURI +
		`"],"allowed_groups":[],"token_name":"万川画布·文本","code_ttl_seconds":60,"secret_digests":["` + hashCode(testSecret) + `"]}`
}

func TestCanvasV1NameReviewScope(t *testing.T) {
	raw := legacyV1NameFixture()
	_, err := decodeConfig(raw)
	require.Error(t, err)
	enabled, ok := legacyCanvasNameConflict(raw)
	require.True(t, enabled && ok)
	enabled, ok = legacyCanvasNameConflict(strings.Replace(raw, `"enabled":true`, `"enabled":false`, 1))
	require.True(t, !enabled && ok)
	for _, other := range []string{
		v1CanvasOption(""),
		strings.Replace(raw, "万川画布·文本", "Other", 1),
		strings.Replace(raw, `"version":1`, `"version":2`, 1),
		strings.Replace(raw, `"enabled":true,`, "", 1),
		strings.Replace(raw, `"enabled":true`, `"enabled":null`, 1),
		strings.Replace(raw, `"allowed_groups":[]`, `"allowed_groups":[null]`, 1),
		strings.Replace(raw, testSiteURL, "", 1),
		strings.Replace(raw, testRedirectURI, "", 1),
		strings.Replace(raw, hashCode(testSecret), "invalid", 1),
		strings.Replace(raw, `"code_ttl_seconds":60`, `"code_ttl_seconds":5`, 1),
		strings.TrimSuffix(raw, "}") + `,"text_token":null}`,
		strings.TrimSuffix(raw, "}") + `,"text_token":{"enabled":false,"models":[],"name":"万川画布·文本"}}`,
		strings.TrimSuffix(raw, "}") + `,"canvas_groups":["studio"]}`,
		strings.TrimSuffix(raw, "}") + `,"extra":true}`,
		strings.TrimSuffix(raw, "}") + `,"enabled":true}`,
	} {
		_, matched := legacyCanvasNameConflict(other)
		assert.False(t, matched)
	}
}

func TestCanvasV1NameReviewPostgres(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	raw := legacyV1NameFixture()
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, raw))
	const path = v1AdminPath + "?review_legacy_name=1"
	require.Equal(t, http.StatusForbidden, f.dashboardRequest(http.MethodGet, path, "").Code)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("role", common.RoleAdminUser).Error)
	require.Equal(t, http.StatusForbidden, f.dashboardRequest(http.MethodGet, path, "").Code)
	f.makeRoot()
	reads := 0
	var unavailable error
	require.NoError(t, f.db.Callback().Query().Before("gorm:query").Register("test:canvas_name_review", func(tx *gorm.DB) {
		if _, option := tx.Statement.Dest.(*model.Option); option {
			reads++
			if unavailable != nil {
				tx.AddError(unavailable)
			}
		}
	}))
	plain := decodeConfigView(t, f.dashboardRequest(http.MethodGet, v1AdminPath, ""))
	require.Equal(t, "CANVAS_LINK_CONFIG_REVIEW_REQUIRED", plain.ValidationCode)
	require.Zero(t, reads)
	get := f.dashboardRequest(http.MethodGet, path, "")
	require.Equal(t, 1, reads)
	require.Equal(t, http.StatusOK, get.Code)
	require.Contains(t, get.Header().Get("Cache-Control"), "no-store")
	var body struct {
		Success bool                         `json:"success"`
		Data    map[string]common.RawMessage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(get.Body.Bytes(), &body))
	require.True(t, body.Success && len(body.Data) == 2)
	require.True(t, string(body.Data["validation_code"]) == `"CANVAS_LINK_V1_NAME_CONFLICT"` && string(body.Data["saved_enabled"]) == "true")
	require.Equal(t, http.StatusNotFound, f.browserRequest(http.MethodGet, "/api/user/auth/canvas-link/config", "").Code)
	for _, tc := range []struct {
		err    error
		status int
	}{
		{gorm.ErrRecordNotFound, http.StatusConflict},
		{gorm.ErrInvalidDB, http.StatusInternalServerError},
	} {
		unavailable = tc.err
		reply := f.dashboardRequest(http.MethodGet, path, "")
		unavailable = nil
		require.Equal(t, tc.status, reply.Code)
		require.False(t, strings.Contains(reply.Body.String(), "saved_enabled"))
	}
	require.True(t, v1StoredValue(t, f) == raw)
	common.OptionMapRWMutex.RLock()
	cached := common.OptionMap[configOptionKey]
	common.OptionMapRWMutex.RUnlock()
	require.True(t, cached == raw)
	for _, entity := range []any{&model.Token{}, &Binding{}, &TextBinding{}} {
		var count int64
		require.NoError(t, f.db.Model(entity).Count(&count).Error)
		require.Zero(t, count)
	}

	// A different saved document cannot confirm the earlier cached diagnosis.
	current := v1CanvasOption("")
	require.NoError(t, model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &raw, current))
	reads = 0
	unconfirmed := f.dashboardRequest(http.MethodGet, path, "")
	require.Zero(t, reads)
	require.Equal(t, http.StatusOK, unconfirmed.Code)
	body.Success, body.Data = false, nil
	require.NoError(t, common.Unmarshal(unconfirmed.Body.Bytes(), &body))
	require.True(t, body.Success && len(body.Data) == 1 && string(body.Data["validation_code"]) == `"CANVAS_LINK_V1_NAME_UNCONFIRMED"`)
	require.True(t, v1StoredValue(t, f) == current)
	common.OptionMapRWMutex.Lock()
	common.OptionMap[configOptionKey] = raw
	common.OptionMapRWMutex.Unlock()
	mismatch := f.dashboardRequest(http.MethodGet, path, "")
	require.Equal(t, http.StatusConflict, mismatch.Code)
	require.Equal(t, "CANVAS_LINK_CONFIG_CHANGED", decodeContract(t, mismatch).Code)
	require.False(t, strings.Contains(mismatch.Body.String(), "CANVAS_LINK_V1_NAME_CONFLICT"))
	require.True(t, v1StoredValue(t, f) == current)
}
