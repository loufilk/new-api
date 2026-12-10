package canvaslink

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFirstExchangeIssuesTextTokenLimitedToTextModels(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	payload := decodeContract(t, recorder)
	require.NotNil(t, payload.Data.TextToken)
	text := payload.Data.TextToken
	assert.Equal(t, defaultTextTokenName, text.Name)
	assert.Equal(t, defaultTextModels(), text.Models)
	assert.NotEqual(t, payload.Data.Token.Id, text.Id)
	assert.NotEqual(t, payload.Data.Token.Key, text.Key)

	var token model.Token
	require.NoError(t, f.db.First(&token, text.Id).Error)
	assert.Equal(t, f.user.Id, token.UserId)
	assert.Equal(t, "sk-"+token.Key, text.Key)
	assert.Equal(t, defaultTextTokenName, token.Name)
	assert.Equal(t, common.TokenStatusEnabled, token.Status)
	assert.Equal(t, int64(-1), token.ExpiredTime)
	assert.True(t, token.UnlimitedQuota, "the text token bills the member wallet like the canvas token")
	assert.True(t, token.SmartRouting, "the text token follows the member's selectable groups")
	assert.Equal(t, "", token.Group)
	assert.True(t, token.ModelLimitsEnabled)
	assert.Equal(t, "claude-opus-5-5,gpt-6.2-sol,gemini-4-argon,deepseek-v4-pro", token.ModelLimits)

	var binding TextBinding
	require.NoError(t, f.db.First(&binding, "user_id = ?", f.user.Id).Error)
	assert.Equal(t, text.Id, binding.TokenId)
	params := f.exchangeAuditParams()
	assert.EqualValues(t, payload.Data.Token.Id, params["token_id"])
	assert.EqualValues(t, text.Id, params["text_token_id"])
	var create model.AuditLog
	require.NoError(t, f.db.First(&create, "action = ?", "canvas_link.text_token.create").Error)
	assert.True(t, create.Success)
	assert.EqualValues(t, text.Id, auditParams(t, create)["token_id"])

	second := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, second.Data.TextToken)
	assert.Equal(t, text.Id, second.Data.TextToken.Id, "a later exchange reuses the bound text token")
	assert.Equal(t, text.Key, second.Data.TextToken.Key)
}

func TestTextTokenModelsAreTheAllowlistNarrowedByTheIssuedToken(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, first.Data.TextToken)

	// A member edit in API Keys can narrow the offered models but never add
	// one, and an allowlist change cannot offer a model the issued key lacks.
	f.configure(func(cfg *Config) { cfg.TextModels = []string{"gpt-6.2-sol", "new-text-model", "claude-opus-5-5"} })
	require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", first.Data.TextToken.Id).
		Update("model_limits", "gpt-image-3,claude-opus-5-5,gpt-6.2-sol").Error)
	edited := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, edited.Data.TextToken)
	assert.Equal(t, []string{"gpt-6.2-sol", "claude-opus-5-5"}, edited.Data.TextToken.Models)

	require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", first.Data.TextToken.Id).
		Update("model_limits_enabled", false).Error)
	unlimited := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, unlimited.Data.TextToken)
	assert.Equal(t, []string{"gpt-6.2-sol", "new-text-model", "claude-opus-5-5"}, unlimited.Data.TextToken.Models,
		"without limits only the configured allowlist is offered")
}

func TestStoredTextTokenOffWinsOverAStaleNodeSetting(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, first.Data.TextToken)
	require.Equal(t, http.StatusOK, f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"text_token_enabled":false}`).Code)
	// Another node has not yet received the saved setting.
	f.configure(func(cfg *Config) {})

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	payload := decodeContract(t, recorder)
	assert.Equal(t, first.Data.Token.Id, payload.Data.Token.Id)
	assert.Nil(t, payload.Data.TextToken)
	assert.Equal(t, "CANVAS_LINK_TEXT_TOKEN_DISABLED", f.exchangeAuditParams()["text_failure_code"])
	var names []string
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Pluck("name", &names).Error)
	assert.Equal(t, []string{defaultTokenName}, names, "no text token is issued again")
}

func TestDisabledTextTokenIsOmittedAndLaterCreatedForLinkedMembers(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.configure(func(cfg *Config) { cfg.TextTokenEnabled = false })
	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "text_token")
	first := decodeContract(t, recorder)
	var count int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.NotContains(t, f.exchangeAuditParams(), "text_failure_code", "a disabled text token is not a failure")

	f.configure(func(cfg *Config) { cfg.TextTokenEnabled = true; cfg.TextTokenName = "Canvas Text" })
	second := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	assert.Equal(t, first.Data.Token.Id, second.Data.Token.Id, "the existing canvas token is kept")
	require.NotNil(t, second.Data.TextToken, "an already linked member receives the text token on the next exchange")
	assert.Equal(t, "Canvas Text", second.Data.TextToken.Name)
	var binding TextBinding
	require.NoError(t, f.db.First(&binding, "user_id = ?", f.user.Id).Error)
	assert.Equal(t, second.Data.TextToken.Id, binding.TokenId)
}

func TestExchangeRecreatesDeletedTextToken(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, first.Data.TextToken)
	require.NoError(t, f.db.Delete(&model.Token{}, first.Data.TextToken.Id).Error)

	second := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	assert.Equal(t, first.Data.Token.Id, second.Data.Token.Id)
	require.NotNil(t, second.Data.TextToken)
	assert.NotEqual(t, first.Data.TextToken.Id, second.Data.TextToken.Id)
	assert.NotEqual(t, first.Data.TextToken.Key, second.Data.TextToken.Key)
	var binding TextBinding
	require.NoError(t, f.db.First(&binding, "user_id = ?", f.user.Id).Error)
	assert.Equal(t, second.Data.TextToken.Id, binding.TokenId)
}

func TestExchangeOmitsUnavailableTextTokenWithoutReplacingIt(t *testing.T) {
	now := common.GetTimestamp()
	for _, test := range []struct {
		name   string
		update map[string]any
	}{
		{name: "disabled", update: map[string]any{"status": common.TokenStatusDisabled}},
		{name: "expired", update: map[string]any{"expired_time": now - 1}},
		{name: "exhausted", update: map[string]any{"unlimited_quota": false, "remain_quota": 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newLinkFixture(t, enabledEnv())
			first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
			require.NotNil(t, first.Data.TextToken)
			require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", first.Data.TextToken.Id).Updates(test.update).Error)

			recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			payload := decodeContract(t, recorder)
			assert.Equal(t, first.Data.Token.Key, payload.Data.Token.Key)
			assert.Nil(t, payload.Data.TextToken)
			assert.NotContains(t, recorder.Body.String(), strings.TrimPrefix(first.Data.TextToken.Key, "sk-"))
			var count int64
			require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
			assert.Equal(t, int64(2), count, "an unavailable text token is not replaced")
			params := f.exchangeAuditParams()
			assert.Equal(t, "CANVAS_LINK_TOKEN_UNAVAILABLE", params["text_failure_code"])
			assert.NotContains(t, params, "failure_code")
		})
	}
}

func TestTextTokenIsRolledBackWhenItsBindingFails(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	require.NoError(t, f.db.Callback().Create().Before("gorm:create").Register("test:fail_text_binding", func(tx *gorm.DB) {
		if tx.Statement.Table == "canvas_link_text_bindings" {
			_ = tx.AddError(errors.New("text binding write failed"))
		}
	}))

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	payload := decodeContract(t, recorder)
	assert.NotEmpty(t, payload.Data.Token.Key, "the canvas token is still returned")
	assert.Nil(t, payload.Data.TextToken)
	var names []string
	require.NoError(t, f.db.Unscoped().Model(&model.Token{}).Where("user_id = ?", f.user.Id).Pluck("name", &names).Error)
	assert.Equal(t, []string{defaultTokenName}, names, "a text token whose binding could not be written must not survive")
	assert.Equal(t, "CANVAS_LINK_INTERNAL_ERROR", f.exchangeAuditParams()["text_failure_code"])
}

func TestLogoutBetweenCanvasAndTextTokensRejectsTheExchange(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	sid, _, ok := strings.Cut(f.refresh, ".")
	require.True(t, ok)
	code := f.issueCode()
	// Each token step validates the session under a row lock. A logout that
	// commits after the canvas token step must still win before any key is
	// returned, so revoke on the second session lock.
	var sessionLocks atomic.Int32
	require.NoError(t, f.db.Callback().Query().Before("gorm:query").Register("test:logout_between_tokens", func(tx *gorm.DB) {
		if _, locked := tx.Statement.Clauses["FOR"]; !locked || tx.Statement.Table != "user_sessions" {
			return
		}
		if sessionLocks.Add(1) == 2 {
			require.NoError(t, f.db.Model(&model.UserSession{}).Where("sid = ?", sid).
				Updates(map[string]any{"status": model.UserSessionStatusRevoked, "revoked_at": common.GetTimestamp()}).Error)
		}
	}))

	recorder := f.exchange(testSecret, code, testRedirectURI)
	assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Equal(t, "CANVAS_LINK_INVALID_CODE", decodeContract(t, recorder).Code)
	assert.NotContains(t, recorder.Body.String(), "sk-")
	assert.EqualValues(t, 2, sessionLocks.Load())
	var names []string
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Pluck("name", &names).Error)
	assert.Equal(t, []string{defaultTokenName}, names, "the canvas token committed before the logout stays bound for a later link")
	assert.Equal(t, "CANVAS_LINK_INVALID_CODE", f.exchangeAuditParams()["failure_code"])
}

func TestConcurrentLaterExchangesCreateOneTextTokenForLinkedMember(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.configure(func(cfg *Config) { cfg.TextTokenEnabled = false })
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	f.configure(func(cfg *Config) {})

	const attempts = 5
	codes := make([]string, attempts)
	for i := range codes {
		codes[i] = f.issueCode()
	}
	results := make([]*httptest.ResponseRecorder, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() { results[i] = f.exchange(testSecret, codes[i], testRedirectURI) })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("concurrent exchanges did not finish")
	}
	var textID int
	for _, recorder := range results {
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		payload := decodeContract(t, recorder)
		assert.Equal(t, first.Data.Token.Id, payload.Data.Token.Id)
		require.NotNil(t, payload.Data.TextToken)
		if textID == 0 {
			textID = payload.Data.TextToken.Id
		}
		assert.Equal(t, textID, payload.Data.TextToken.Id)
	}
	var count int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ? AND name = ?", f.user.Id, defaultTextTokenName).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var creates int64
	require.NoError(t, f.db.Model(&model.AuditLog{}).Where("action = ?", "canvas_link.text_token.create").Count(&creates).Error)
	assert.Equal(t, int64(1), creates)
}

func TestTextExchangeUsesStoredModelListOnStaleNode(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	save := f.dashboardRequest(http.MethodPut, "/api/option/canvas-link",
		`{"text_models":["current-text"],"text_token_name":"Current text key"}`)
	require.Equal(t, http.StatusOK, save.Code)
	f.configure(func(cfg *Config) { cfg.TextModels = []string{"removed-text"} })

	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, first.Data.TextToken)
	var issued model.Token
	require.NoError(t, f.db.First(&issued, first.Data.TextToken.Id).Error)
	assert.True(t, issued.ModelLimitsEnabled)
	assert.Equal(t, "current-text", issued.ModelLimits)
	assert.Equal(t, "Current text key", issued.Name)
	assert.Equal(t, []string{"current-text"}, first.Data.TextToken.Models)

	// Reusing a key with broader member-edited limits still only offers
	// models in the authoritative list.
	require.NoError(t, f.db.Model(&issued).Update("model_limits", "removed-text,current-text").Error)
	next := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, next.Data.TextToken)
	assert.Equal(t, issued.Id, next.Data.TextToken.Id)
	assert.Equal(t, []string{"current-text"}, next.Data.TextToken.Models)
}

func TestFirstDisablingSaveWaitsForInFlightTextBinding(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	f.makeRoot()
	code := f.issueCode()
	holding := make(chan int, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var workers sync.WaitGroup
	defer func() {
		unblock()
		workers.Wait()
	}()
	require.NoError(t, f.db.Callback().Create().Before("gorm:create").Register("test:pause_text_binding", func(tx *gorm.DB) {
		if tx.Statement.Table != "canvas_link_text_bindings" {
			return
		}
		var pid int
		if err := tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
			_ = tx.AddError(err)
			return
		}
		holding <- pid
		<-release
	}))

	exchanged := make(chan *httptest.ResponseRecorder, 1)
	workers.Go(func() { exchanged <- f.exchange(testSecret, code, testRedirectURI) })
	var pid int
	select {
	case pid = <-holding:
	case <-time.After(10 * time.Second):
		t.Fatal("exchange did not reach the uncommitted binding")
	}
	saved := make(chan *httptest.ResponseRecorder, 1)
	workers.Go(func() {
		saved <- f.dashboardRequest(http.MethodPut, "/api/option/canvas-link", `{"text_token_enabled":false}`)
	})
	// Observe the save waiting for this exact transaction on the database.
	// No setting exists yet, so locking just the option row cannot pass.
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.db.Raw(`SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE wait_event = 'advisory' AND ? = ANY(pg_blocking_pids(pid)))`, pid).Scan(&waiting).Error
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	unblock()
	issued := decodeContract(t, <-exchanged)
	require.NotNil(t, issued.Data.TextToken)
	view := decodeConfigView(t, <-saved)
	assert.Zero(t, view.TextTokensPendingRevocation)
	_, err := model.ValidateUserToken(strings.TrimPrefix(issued.Data.TextToken.Key, "sk-"))
	require.Error(t, err)
	_, err = model.ValidateUserToken(strings.TrimPrefix(issued.Data.Token.Key, "sk-"))
	require.NoError(t, err)
}
