package canvaslink

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func (f *linkFixture) makeRoot() {
	f.t.Helper()
	require.NoError(f.t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("role", common.RoleRootUser).Error)
	f.user.Role = common.RoleRootUser
}

func (f *linkFixture) dashboardRequest(method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, testOrigin+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", testOrigin)
	request.Header.Set("Authorization", "Bearer "+f.access)
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

func decodeConfigView(t *testing.T, recorder *httptest.ResponseRecorder) configView {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response struct {
		Data configView `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response.Data
}

func TestAdminConfigPersistsWithoutExposingSecrets(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	assert.Equal(t, http.StatusForbidden, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", "").Code)
	f.makeRoot()
	initial := decodeConfigView(t, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", ""))
	assert.Equal(t, "disabled", initial.Status)
	assert.Equal(t, []string{"site_url", "redirect_uris", "secret"}, initial.MissingFields)
	assert.Equal(t, "default", initial.ConfigurationSource)

	body, err := common.Marshal(map[string]any{"site_url": testSiteURL, "enabled": true, "secret": testSecret})
	require.NoError(t, err)
	saved := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", string(body))
	view := decodeConfigView(t, saved)
	assert.Equal(t, "ready", view.Status)
	assert.Equal(t, []string{testRedirectURI}, view.RedirectURIs)
	assert.Equal(t, "database", view.ConfigurationSource)
	assert.True(t, view.SecretConfigured)
	assert.Equal(t, 1, view.SecretSlots)
	assert.Empty(t, view.MissingFields)
	assert.NotContains(t, saved.Body.String(), testSecret)
	assert.NotContains(t, saved.Body.String(), hashCode(testSecret))
	var option model.Option
	require.NoError(t, f.db.Where("key = ?", configOptionKey).First(&option).Error)
	assert.NotContains(t, option.Value, testSecret)
	assert.Contains(t, option.Value, hashCode(testSecret))
	assert.Contains(t, saved.Header().Get("Cache-Control"), "no-store")

	generic := f.dashboardRequest(http.MethodGet, "/api/option/", "")
	require.Equal(t, http.StatusOK, generic.Code, generic.Body.String())
	assert.NotContains(t, generic.Body.String(), configOptionKey)
	assert.NotContains(t, generic.Body.String(), hashCode(testSecret))
	write := f.dashboardRequest(http.MethodPut, "/api/option/", `{"key":"CanvasLinkConfigSecret","value":"{}"}`)
	assert.Equal(t, http.StatusBadRequest, write.Code)

	// A fresh node reads the shared option value rather than its empty env.
	other := &handler{cfg: Config{TokenName: defaultTokenName, CodeTTLSeconds: defaultCodeTTLSeconds}}
	reloaded, source, err := other.runtimeConfig()
	require.NoError(t, err)
	assert.Equal(t, "database", source)
	assert.True(t, reloaded.secretMatches(testSecret))
	require.Equal(t, http.StatusOK, f.exchange(testSecret, f.issueCode(), testRedirectURI).Code)

	for _, row := range f.auditActions() {
		encoded, err := common.Marshal(row)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), testSecret)
		assert.NotContains(t, string(encoded), hashCode(testSecret))
	}
}

func TestAdminRotationAndDisableApplyWithoutRestart(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	pending := f.issueCode()
	rotation := f.dashboardRequest(http.MethodPost, "/api/option/canvas-link/rotate-secret", `{}`)
	require.Equal(t, http.StatusOK, rotation.Code, rotation.Body.String())
	var rotated struct {
		Data struct {
			Secret string     `json:"secret"`
			Config configView `json:"config"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rotation.Body.Bytes(), &rotated))
	assert.Len(t, rotated.Data.Secret, 43)
	assert.Equal(t, 2, rotated.Data.Config.SecretSlots)
	assert.Contains(t, rotation.Header().Get("Cache-Control"), "no-store")
	view := f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", "")
	assert.NotContains(t, view.Body.String(), rotated.Data.Secret)
	assert.NotContains(t, view.Body.String(), hashCode(rotated.Data.Secret))
	assert.Equal(t, http.StatusOK, f.exchange(testSecret, pending, testRedirectURI).Code, "previous primary remains valid during rollover")
	assert.Equal(t, http.StatusOK, f.exchange(rotated.Data.Secret, f.issueCode(), testRedirectURI).Code)
	assert.Equal(t, http.StatusUnauthorized, f.exchange(testNextSecret, f.issueCode(), testRedirectURI).Code, "rotation has at most two slots")
	retired := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"remove_previous_secret":true}`)
	assert.Equal(t, 1, decodeConfigView(t, retired).SecretSlots)
	assert.NotContains(t, retired.Body.String(), rotated.Data.Secret)
	assert.Equal(t, http.StatusOK, f.exchange(rotated.Data.Secret, f.issueCode(), testRedirectURI).Code, "current secret is preserved")
	assert.Equal(t, http.StatusUnauthorized, f.exchange(testSecret, f.issueCode(), testRedirectURI).Code, "previous secret is retired without a second rotation")

	disable := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"enabled":false}`)
	assert.Equal(t, "disabled", decodeConfigView(t, disable).Status)
	assert.Equal(t, http.StatusNotFound, f.authorize(testRedirectURI, testState).Code)
	assert.Equal(t, http.StatusNotFound, f.exchange(rotated.Data.Secret, "unused", testRedirectURI).Code)
	reenable := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"enabled":true,"secret":""}`)
	assert.True(t, decodeConfigView(t, reenable).SecretConfigured, "empty secret input preserves existing configuration")
	assert.Equal(t, http.StatusOK, f.exchange(rotated.Data.Secret, f.issueCode(), testRedirectURI).Code)
}

func TestAdminRejectsIncompleteConfigOriginAndPAT(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	f.makeRoot()
	for _, body := range []string{
		`{"enabled":true}`, `{"site_url":"http://public.example","secret":"` + testSecret + `"}`,
		`{"site_url":"https://canvas.example/?redirect=x"}`, `{"secret":"short"}`,
		`{"site_url":"https://canvas.example","redirect_uris":["https://canvas.example/api/auth/callback?state=fixed"]}`,
	} {
		recorder := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", body)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
	request := httptest.NewRequest(http.MethodPut, testOrigin+"/api/option/canvas-link", strings.NewReader(`{"enabled":false}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://untrusted.example")
	request.Header.Set("Authorization", "Bearer "+f.access)
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + suffix
	token := model.UserAccessToken{Name: "canvas-admin", TokenHash: model.AccessTokenFingerprint(pat), TokenHint: model.AccessTokenHint(pat)}
	require.NoError(t, token.SetScopes([]string{"option:read", "option:write"}))
	require.NoError(t, model.CreateUserAccessToken(f.user.Id, &token, service.AccessTokenMaxPerUser))
	f.access = pat
	for _, path := range []string{"/api/option/canvas-link", "/api/option/canvas-link/rotate-secret"} {
		recorder := f.dashboardRequest(http.MethodPost, path, `{}`)
		if path == "/api/option/canvas-link" {
			recorder = f.dashboardRequest(http.MethodGet, path, "")
		}
		assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	}
}

func TestCanvasSchemaRequiresCurrentColumnsWithoutDDL(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec("SET TRANSACTION READ ONLY").Error)
		return CheckSchema(t.Context(), tx)
	}))
	require.NoError(t, f.db.Exec("ALTER TABLE canvas_link_codes DROP COLUMN auth_version").Error)
	err := CheckSchema(t.Context(), f.db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "run CORE_IM21_MIGRATION_MODE=migrate")
}

func TestConfigCASDoesNotOverwriteConcurrentSecretRotation(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	// Seed a database record, then capture the same snapshot on two nodes.
	require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"token_name":"Canvas Studio"}`).Code)
	var before model.Option
	require.NoError(t, f.db.Where("key = ?", configOptionKey).First(&before).Error)
	stale, err := decodeConfig(before.Value)
	require.NoError(t, err)
	rotation := f.dashboardRequest(http.MethodPost, "/api/option/canvas-link/rotate-secret", `{}`)
	require.Equal(t, http.StatusOK, rotation.Code, rotation.Body.String())
	stale.TokenName = "old node edit"
	staleRaw, err := encodeConfig(stale)
	require.NoError(t, err)
	err = model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &before.Value, staleRaw)
	assert.ErrorIs(t, err, model.ErrOptionChanged)
	err = model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, nil, staleRaw)
	assert.ErrorIs(t, err, model.ErrOptionChanged, "concurrent first setup cannot replace an existing configuration")
	var after model.Option
	require.NoError(t, f.db.Where("key = ?", configOptionKey).First(&after).Error)
	assert.NotEqual(t, before.Value, after.Value)
	cfg, err := decodeConfig(after.Value)
	require.NoError(t, err)
	assert.Equal(t, "Canvas Studio", cfg.TokenName)
	var result struct {
		Data struct {
			Secret string `json:"secret"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rotation.Body.Bytes(), &result))
	assert.True(t, cfg.secretMatches(result.Data.Secret))
	assert.True(t, cfg.secretMatches(testSecret))
}

// A reload that read the options before a save committed must not publish
// its older record over the saved one.
func TestSavedConfigSurvivesReloadHoldingEarlierSnapshot(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"token_name":"Before"}`))
	var before model.Option
	require.NoError(t, f.db.Where("key = ?", configOptionKey).First(&before).Error)
	cfg, err := decodeConfig(before.Value)
	require.NoError(t, err)
	cfg.TokenName = "After"
	after, err := encodeConfig(cfg)
	require.NoError(t, err)

	read := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var workers sync.WaitGroup
	defer func() {
		unblock()
		workers.Wait()
	}()
	var reloadRead sync.Once
	require.NoError(t, f.db.Callback().Query().After("gorm:query").Register("test:hold_option_snapshot", func(tx *gorm.DB) {
		if _, filtered := tx.Statement.Clauses["WHERE"]; tx.Statement.Table != "options" || filtered {
			return
		}
		reloadRead.Do(func() {
			close(read)
			<-release
		})
	}))

	reloaded := make(chan error, 1)
	workers.Go(func() { reloaded <- model.LoadOptionsFromDatabase() })
	select {
	case <-read:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "reload did not read the options")
	}
	saved := make(chan error, 1)
	workers.Go(func() {
		saved <- model.CompareAndSwapPrivateOption(t.Context(), configOptionKey, &before.Value, after)
	})
	// The save has to wait for the reload. The bounded wait only gives a save
	// that does not wait the time to commit and publish first.
	var saveErr error
	select {
	case saveErr = <-saved:
		unblock()
	case <-time.After(500 * time.Millisecond):
		unblock()
		saveErr = <-saved
	}
	require.NoError(t, saveErr)
	require.NoError(t, <-reloaded)
	assert.Equal(t, "After", decodeConfigView(t, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", "")).TokenName)
}

func TestAdminTextTokenSettingsPersistAndApplyToExchange(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	initial := decodeConfigView(t, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", ""))
	assert.True(t, initial.TextTokenEnabled)
	assert.Equal(t, defaultTextTokenName, initial.TextTokenName)
	assert.Equal(t, defaultTextModels(), initial.TextModels)

	for _, body := range []string{
		`{"text_models":[]}`,
		`{"text_models":["a,b"]}`,
		`{"text_token_name":"Canvas Studio"}`,
		`{"text_models":["text-a","gpt-image-3"]}`,
	} {
		recorder := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", body)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, body)
		assert.Equal(t, "CANVAS_LINK_INVALID_CONFIG", decodeContract(t, recorder).Code, body)
	}

	saved := decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link",
		`{"text_token_name":" 画布文本 ","text_models":[" text-a ","text-b","text-a"]}`))
	assert.True(t, saved.TextTokenEnabled)
	assert.Equal(t, "画布文本", saved.TextTokenName)
	assert.Equal(t, []string{"text-a", "text-b"}, saved.TextModels)
	reloaded := decodeConfigView(t, f.dashboardRequest(http.MethodGet, "/api/option/canvas-link", ""))
	assert.Equal(t, saved.TextModels, reloaded.TextModels)
	assert.Equal(t, "database", reloaded.ConfigurationSource)

	var audit model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "canvas_link.config.update").Order("id DESC").First(&audit).Error)
	assert.Equal(t, true, auditParams(t, audit)["text_token_enabled"])
	assert.EqualValues(t, 2, auditParams(t, audit)["text_models_count"])

	payload := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, payload.Data.TextToken)
	assert.Equal(t, "画布文本", payload.Data.TextToken.Name)
	assert.Equal(t, []string{"text-a", "text-b"}, payload.Data.TextToken.Models)

	disabled := decodeConfigView(t, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"text_token_enabled":false}`))
	assert.False(t, disabled.TextTokenEnabled)
	assert.Equal(t, []string{"text-a", "text-b"}, disabled.TextModels, "turning the text token off keeps its allowlist")
	assert.Zero(t, disabled.TextTokensPendingRevocation)
	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "text_token")
	assert.Equal(t, payload.Data.Token.Id, decodeContract(t, recorder).Data.Token.Id, "the canvas token is kept")
}

func TestTurningTheTextTokenOffDeletesIssuedTextTokens(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, first.Data.TextToken)
	textKey := strings.TrimPrefix(first.Data.TextToken.Key, "sk-")
	_, err := model.ValidateUserToken(textKey)
	require.NoError(t, err)

	disabled := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"text_token_enabled":false}`)
	require.Equal(t, http.StatusOK, disabled.Code, disabled.Body.String())
	assert.NotContains(t, disabled.Body.String(), "text_tokens_pending_revocation")
	_, err = model.ValidateUserToken(textKey)
	assert.Error(t, err, "a revoked text key no longer authenticates")
	_, err = model.ValidateUserToken(strings.TrimPrefix(first.Data.Token.Key, "sk-"))
	assert.NoError(t, err, "the canvas key is untouched")
	var audit model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "canvas_link.config.update").Order("id DESC").First(&audit).Error)
	assert.EqualValues(t, 1, auditParams(t, audit)["text_tokens_revoked"])
	assert.EqualValues(t, 0, auditParams(t, audit)["text_tokens_revoke_failed"])
	encoded, err := common.Marshal(audit)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), textKey)

	require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"text_token_enabled":true}`).Code)
	again := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, again.Data.TextToken, "turning it back on issues a new text token")
	assert.NotEqual(t, first.Data.TextToken.Id, again.Data.TextToken.Id)
	assert.NotEqual(t, first.Data.TextToken.Key, again.Data.TextToken.Key)
}

func TestNonTextModelsRejectsMediaAndNonChatModels(t *testing.T) {
	text := []constant.EndpointType{constant.EndpointTypeOpenAI}
	catalogue := []model.Pricing{
		{ModelName: "chat-model", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI}, OutputModalities: []string{"text"}},
		{ModelName: "image-output", SupportedEndpointTypes: text, OutputModalities: []string{"image"}},
		{ModelName: "video-model", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeOpenAIVideo}},
		{ModelName: "embed-model", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeEmbeddings, constant.EndpointTypeOpenAI}},
		{ModelName: "rerank-model", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeJinaRerank}},
		{ModelName: "search-tool", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeDeepSeekToolsSearch}},
		{ModelName: "mixed-output", SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeGemini}, OutputModalities: []string{"text", "image"}},
	}
	names := []string{"chat-model", "image-output", "video-model", "embed-model", "rerank-model", "search-tool",
		"mixed-output", "gpt-image-3", "unknown-model"}
	assert.Equal(t, []string{"image-output", "video-model", "embed-model", "rerank-model", "search-tool", "gpt-image-3"},
		nonTextModels(names, catalogue))
	assert.Empty(t, nonTextModels(defaultTextModels(), catalogue))
}

func TestCanvasSchemaRequiresTextBindingTable(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	require.NoError(t, CheckSchema(t.Context(), f.db))
	require.NoError(t, f.db.Migrator().DropTable(&TextBinding{}))
	err := CheckSchema(t.Context(), f.db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "run CORE_IM21_MIGRATION_MODE=migrate")
}
