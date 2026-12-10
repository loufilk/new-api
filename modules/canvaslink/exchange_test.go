package canvaslink

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestExchangeRequiresSharedSecret(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	code := f.issueCode()
	for name, secret := range map[string]string{
		"missing":          "",
		"wrong":            strings.Repeat("x", len(testSecret)),
		"prefix of secret": testSecret[:32],
		"secret plus byte": testSecret + "x",
	} {
		t.Run(name, func(t *testing.T) {
			recorder := f.exchange(secret, code, testRedirectURI)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
			assert.Equal(t, "CANVAS_LINK_UNAUTHORIZED", decodeContract(t, recorder).Code)
		})
	}
	var record Code
	require.NoError(t, f.db.First(&record, "code_hash = ?", hashCode(code)).Error)
	assert.Zero(t, record.UsedAt, "a rejected secret must not consume the code")

	t.Run("rotation secret is accepted", func(t *testing.T) {
		recorder := f.exchange(testNextSecret, code, testRedirectURI)
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})
}

func TestExchangeRejectsInvalidCodesWithoutDistinguishingReason(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	now := common.GetTimestamp()
	require.NoError(t, f.db.Create(&Code{CodeHash: hashCode("expired-code"), UserId: f.user.Id, RedirectURI: testRedirectURI, ExpiresAt: now - 1, CreatedAt: now - 61}).Error)
	used := f.issueCode()
	require.Equal(t, http.StatusOK, f.exchange(testSecret, used, testRedirectURI).Code)
	mismatched := f.issueCode()

	for _, test := range []struct{ name, code, redirectURI string }{
		{name: "missing code", code: "", redirectURI: testRedirectURI},
		{name: "unknown code", code: "unknown-code", redirectURI: testRedirectURI},
		{name: "expired code", code: "expired-code", redirectURI: testRedirectURI},
		{name: "used code", code: used, redirectURI: testRedirectURI},
		{name: "redirect mismatch", code: mismatched, redirectURI: "https://canvas.example/other"},
		{name: "redirect differs only in case", code: mismatched, redirectURI: strings.ToUpper(testRedirectURI)},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := f.exchange(testSecret, test.code, test.redirectURI)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			payload := decodeContract(t, recorder)
			assert.Equal(t, "CANVAS_LINK_INVALID_CODE", payload.Code)
			assert.Equal(t, "Invalid or expired authorization code", payload.Message)
		})
	}
}

func TestExchangeSameCodeConcurrentlySucceedsOnce(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	code := f.issueCode()
	const attempts = 8
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() { statuses[i] = f.exchange(testSecret, code, testRedirectURI).Code })
	}
	wg.Wait()
	succeeded := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			succeeded++
		} else {
			assert.Equal(t, http.StatusBadRequest, status)
		}
	}
	assert.Equal(t, 1, succeeded)
}

func TestFirstExchangeCreatesCanvasTokenAndReusesIt(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	previousAutoGroup := setting.DefaultUseAutoGroup
	t.Cleanup(func() { setting.DefaultUseAutoGroup = previousAutoGroup })
	setting.DefaultUseAutoGroup = true
	code := f.issueCode()
	var logs bytes.Buffer
	previousOut, previousErr := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = &logs, &logs
	recorder := f.exchange(testSecret, code, testRedirectURI)
	second := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	gin.DefaultWriter, gin.DefaultErrorWriter = previousOut, previousErr

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	payload := decodeContract(t, recorder)
	assert.True(t, payload.Success)
	assert.Equal(t, f.user.Id, payload.Data.User.Id)
	assert.Equal(t, "canvas-member", payload.Data.User.Username)
	assert.Equal(t, "Canvas Member", payload.Data.User.DisplayName)
	assert.Equal(t, "default", payload.Data.User.Group)
	assert.Equal(t, common.RoleCommonUser, payload.Data.User.Role)
	assert.Equal(t, "Canvas Studio", payload.Data.Token.Name)

	var token model.Token
	require.NoError(t, f.db.First(&token, "user_id = ? AND name = ?", f.user.Id, defaultTokenName).Error)
	assert.Equal(t, payload.Data.Token.Id, token.Id)
	assert.Equal(t, "sk-"+token.Key, payload.Data.Token.Key)
	assert.Equal(t, "Canvas Studio", token.Name)
	assert.Equal(t, common.TokenStatusEnabled, token.Status)
	assert.Equal(t, int64(-1), token.ExpiredTime)
	assert.True(t, token.UnlimitedQuota)
	assert.Equal(t, "", token.Group)
	assert.True(t, token.SmartRouting)
	assert.False(t, token.ModelLimitsEnabled, "the canvas token is not limited to text models")

	var binding Binding
	require.NoError(t, f.db.First(&binding, "user_id = ?", f.user.Id).Error)
	assert.Equal(t, token.Id, binding.TokenId)

	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	assert.Equal(t, token.Id, decodeContract(t, second).Data.Token.Id, "a later exchange reuses the bound token")

	var actions []string
	for _, audit := range f.auditActions() {
		actions = append(actions, audit.Action)
		encoded, err := common.Marshal(audit)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), token.Key, "audit events must not contain the API key")
		assert.NotContains(t, string(encoded), strings.TrimPrefix(payload.Data.TextToken.Key, "sk-"), "audit events must not contain the text API key")
		assert.NotContains(t, string(encoded), code, "audit events must not contain the authorization code")
	}
	assert.Equal(t, []string{
		"canvas_link.authorize", "canvas_link.token.create", "canvas_link.text_token.create", "canvas_link.exchange",
		"canvas_link.authorize", "canvas_link.exchange",
	}, actions)
	assert.NotContains(t, logs.String(), token.Key, "server logs must not contain the API key")
	assert.NotContains(t, logs.String(), strings.TrimPrefix(payload.Data.TextToken.Key, "sk-"), "server logs must not contain the text API key")
	assert.NotContains(t, logs.String(), code)
}

func TestConcurrentFirstExchangesCreateOneToken(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	const attempts = 5
	codes := make([]string, attempts)
	for i := range codes {
		codes[i] = f.issueCode()
	}
	results := make([]contractResponse, attempts)
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			recorder := f.exchange(testSecret, codes[i], testRedirectURI)
			statuses[i] = recorder.Code
			results[i] = decodeContract(t, recorder)
		})
	}
	wg.Wait()
	for i := range attempts {
		require.Equal(t, http.StatusOK, statuses[i], results[i].Code)
		assert.Equal(t, results[0].Data.Token.Id, results[i].Data.Token.Id)
		assert.Equal(t, results[0].Data.Token.Key, results[i].Data.Token.Key)
		require.NotNil(t, results[i].Data.TextToken)
		assert.Equal(t, results[0].Data.TextToken.Id, results[i].Data.TextToken.Id)
		assert.Equal(t, results[0].Data.TextToken.Key, results[i].Data.TextToken.Key)
	}
	for name, want := range map[string]int64{defaultTokenName: 1, defaultTextTokenName: 1} {
		var count int64
		require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ? AND name = ?", f.user.Id, name).Count(&count).Error)
		assert.Equal(t, want, count, name)
	}
	var textBindings int64
	require.NoError(t, f.db.Model(&TextBinding{}).Count(&textBindings).Error)
	assert.Equal(t, int64(1), textBindings)
	for _, action := range []string{"canvas_link.token.create", "canvas_link.text_token.create"} {
		var creates int64
		require.NoError(t, f.db.Model(&model.AuditLog{}).Where("action = ?", action).Count(&creates).Error)
		assert.Equal(t, int64(1), creates, action)
	}
}

func TestExchangeRejectsUnavailableBoundToken(t *testing.T) {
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
			require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", first.Data.Token.Id).Updates(test.update).Error)

			recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
			assert.Equal(t, http.StatusConflict, recorder.Code)
			payload := decodeContract(t, recorder)
			assert.Equal(t, "CANVAS_LINK_TOKEN_UNAVAILABLE", payload.Code)
			assert.Empty(t, payload.Data.Token.Key)
			var count int64
			require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
			assert.Equal(t, int64(2), count, "an unavailable token is not replaced and the text token is untouched")
		})
	}
}

func TestExchangeRecreatesDeletedToken(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NoError(t, f.db.Delete(&model.Token{}, first.Data.Token.Id).Error)

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	second := decodeContract(t, recorder)
	assert.NotEqual(t, first.Data.Token.Id, second.Data.Token.Id)
	assert.NotEqual(t, first.Data.Token.Key, second.Data.Token.Key)
	var binding Binding
	require.NoError(t, f.db.First(&binding, "user_id = ?", f.user.Id).Error)
	assert.Equal(t, second.Data.Token.Id, binding.TokenId)
}

func TestExchangeDoesNotReturnAnotherOwnersBoundToken(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	first := decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotZero(t, first.Data.Token.Id)
	require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", first.Data.Token.Id).Update("user_id", f.user.Id+1).Error)
	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code)
	second := decodeContract(t, recorder)
	assert.NotEqual(t, first.Data.Token.Id, second.Data.Token.Id)
	assert.NotEqual(t, first.Data.Token.Key, second.Data.Token.Key)
}

func TestExchangeEnforcesTokenLimit(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	operation_setting.GetTokenSetting().MaxUserTokens = 1
	require.NoError(t, f.db.Create(&model.Token{UserId: f.user.Id, Name: "existing", Key: strings.Repeat("k", 48), Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Equal(t, "CANVAS_LINK_TOKEN_LIMIT", decodeContract(t, recorder).Code)
	var bindings int64
	require.NoError(t, f.db.Model(&Binding{}).Count(&bindings).Error)
	assert.Zero(t, bindings, "a rejected creation records no binding")

	// One free slot links the member with the canvas token; the text token
	// over the limit is omitted instead of failing the link.
	operation_setting.GetTokenSetting().MaxUserTokens = 2
	recorder = f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, "the member can link after freeing a token slot")
	payload := decodeContract(t, recorder)
	assert.NotEmpty(t, payload.Data.Token.Key)
	assert.Nil(t, payload.Data.TextToken)
	assert.NotContains(t, recorder.Body.String(), "text_token")
	var textBindings int64
	require.NoError(t, f.db.Model(&TextBinding{}).Count(&textBindings).Error)
	assert.Zero(t, textBindings, "a rejected text token creation records no binding")
	assert.Equal(t, "CANVAS_LINK_TOKEN_LIMIT", f.exchangeAuditParams()["text_failure_code"])

	operation_setting.GetTokenSetting().MaxUserTokens = 3
	payload = decodeContract(t, f.exchange(testSecret, f.issueCode(), testRedirectURI))
	require.NotNil(t, payload.Data.TextToken, "the text token is created once a slot is free")
}

func TestExchangeRejectsDisabledOrDeletedUser(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(f *linkFixture)
	}{
		{name: "disabled", mutate: func(f *linkFixture) {
			require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("status", common.UserStatusDisabled).Error)
		}},
		{name: "deleted", mutate: func(f *linkFixture) {
			require.NoError(t, f.db.Delete(&model.User{}, f.user.Id).Error)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newLinkFixture(t, enabledEnv())
			code := f.issueCode()
			test.mutate(f)
			recorder := f.exchange(testSecret, code, testRedirectURI)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
			assert.Equal(t, "CANVAS_LINK_USER_DISABLED", decodeContract(t, recorder).Code)
			var count int64
			require.NoError(t, f.db.Model(&model.Token{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestExchangeRechecksGroupAdmission(t *testing.T) {
	env := enabledEnv()
	env["CANVAS_LINK_ALLOWED_GROUPS"] = "default"
	f := newLinkFixture(t, env)
	code := f.issueCode()
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("group", "other").Error)

	recorder := f.exchange(testSecret, code, testRedirectURI)
	assert.Equal(t, http.StatusForbidden, recorder.Code)
	payload := decodeContract(t, recorder)
	assert.Equal(t, "CANVAS_LINK_NOT_ALLOWED", payload.Code)
	assert.Empty(t, payload.Data.Token.Key)
	var count int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
	assert.Zero(t, count, "a member outside the allowed groups receives no token")

	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("group", "default").Error)
	assert.Equal(t, http.StatusBadRequest, f.exchange(testSecret, code, testRedirectURI).Code, "the rejected code stays consumed")
}

func TestTokenCreationIsRolledBackWhenBindingFails(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	// The binding write fails after the token row was inserted in the same
	// transaction.
	require.NoError(t, f.db.Callback().Create().Before("gorm:create").Register("test:fail_binding", func(tx *gorm.DB) {
		if tx.Statement.Table == "canvas_link_bindings" {
			_ = tx.AddError(errors.New("binding write failed"))
		}
	}))

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Equal(t, "CANVAS_LINK_INTERNAL_ERROR", decodeContract(t, recorder).Code)
	var count int64
	require.NoError(t, f.db.Unscoped().Model(&model.Token{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
	assert.Zero(t, count, "a token whose binding could not be written must not survive")
}

func TestTokenCreationIsNotWrittenToSQLLog(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	var sqlLog bytes.Buffer
	model.DB = f.db.Session(&gorm.Session{Logger: gormlogger.New(log.New(&sqlLog, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})})

	recorder := f.exchange(testSecret, f.issueCode(), testRedirectURI)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	payload := decodeContract(t, recorder)
	key := strings.TrimPrefix(payload.Data.Token.Key, "sk-")
	require.NotEmpty(t, key)
	require.NotNil(t, payload.Data.TextToken)
	textKey := strings.TrimPrefix(payload.Data.TextToken.Key, "sk-")
	require.NotEmpty(t, textKey)
	assert.Contains(t, sqlLog.String(), "canvas_link_codes", "debug SQL logging is active for the exchange")
	assert.NotContains(t, sqlLog.String(), key, "the SQL log must not contain the API key")
	assert.NotContains(t, sqlLog.String(), textKey, "the SQL log must not contain the text API key")
}

func TestTokenLimitIsCheckedUnderTheOwnerLock(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	operation_setting.GetTokenSetting().MaxUserTokens = 1
	code := f.issueCode()
	owner := f.db.Begin()
	require.NoError(t, owner.Error)
	t.Cleanup(func() { _ = owner.Rollback().Error })
	var userID int
	require.NoError(t, owner.Raw("SELECT id FROM users WHERE id = ? FOR UPDATE", f.user.Id).Scan(&userID).Error)
	require.NoError(t, owner.Create(&model.Token{UserId: f.user.Id, Name: "dashboard", Key: strings.Repeat("d", 48),
		Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)
	reached := make(chan struct{})
	var once sync.Once
	require.NoError(t, f.db.Callback().Query().Before("gorm:query").Register("test:waiting_owner", func(tx *gorm.DB) {
		if _, locked := tx.Statement.Clauses["FOR"]; locked && tx.Statement.Table == "users" {
			once.Do(func() { close(reached) })
		}
	}))
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- f.exchange(testSecret, code, testRedirectURI) }()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("exchange did not reach the owner lock")
	}
	require.NoError(t, owner.Commit().Error)
	select {
	case recorder := <-result:
		assert.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		assert.Equal(t, "CANVAS_LINK_TOKEN_LIMIT", decodeContract(t, recorder).Code)
	case <-time.After(5 * time.Second):
		t.Fatal("exchange did not finish after owner commit")
	}
	var canvasTokens int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ? AND name = ?", f.user.Id, defaultTokenName).Count(&canvasTokens).Error)
	assert.Zero(t, canvasTokens)
}

func TestExchangeRejectsSessionOrAuthVersionRevocation(t *testing.T) {
	for _, kind := range []string{"session", "auth_version"} {
		t.Run(kind, func(t *testing.T) {
			f := newLinkFixture(t, enabledEnv())
			code := f.issueCode()
			if kind == "session" {
				require.NoError(t, f.db.Model(&model.UserSession{}).Where("user_id = ?", f.user.Id).
					Updates(map[string]any{"status": model.UserSessionStatusRevoked, "revoked_at": common.GetTimestamp()}).Error)
			} else {
				require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("auth_version", f.user.AuthVersion+1).Error)
			}
			recorder := f.exchange(testSecret, code, testRedirectURI)
			assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			assert.Equal(t, "CANVAS_LINK_INVALID_CODE", decodeContract(t, recorder).Code)
			var count int64
			require.NoError(t, f.db.Model(&model.Token{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestConcurrentLogoutWinsBeforeNewOrExistingKeyDisclosure(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "new_binding"
		if existing {
			name = "existing_binding"
		}
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t, enabledEnv())
			if existing {
				require.Equal(t, http.StatusOK, f.exchange(testSecret, f.issueCode(), testRedirectURI).Code)
			}
			code := f.issueCode()
			sid, _, ok := strings.Cut(f.refresh, ".")
			require.True(t, ok)
			revocation := f.db.Begin()
			require.NoError(t, revocation.Error)
			t.Cleanup(func() { _ = revocation.Rollback().Error })
			var lockedSID string
			require.NoError(t, revocation.Raw("SELECT sid FROM user_sessions WHERE sid = ? FOR UPDATE", sid).Scan(&lockedSID).Error)
			reached := make(chan struct{})
			var once sync.Once
			require.NoError(t, f.db.Callback().Query().Before("gorm:query").Register("test:waiting_session", func(tx *gorm.DB) {
				if _, locked := tx.Statement.Clauses["FOR"]; locked && tx.Statement.Table == "user_sessions" {
					once.Do(func() { close(reached) })
				}
			}))
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() { result <- f.exchange(testSecret, code, testRedirectURI) }()
			select {
			case <-reached:
			case <-time.After(5 * time.Second):
				t.Fatal("exchange did not lock its authorizing session")
			}
			require.NoError(t, revocation.Model(&model.UserSession{}).Where("sid = ?", sid).
				Updates(map[string]any{"status": model.UserSessionStatusRevoked, "revoked_at": common.GetTimestamp()}).Error)
			require.NoError(t, revocation.Commit().Error)
			select {
			case recorder := <-result:
				assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				assert.Equal(t, "CANVAS_LINK_INVALID_CODE", decodeContract(t, recorder).Code)
				assert.NotContains(t, recorder.Body.String(), "sk-")
			case <-time.After(5 * time.Second):
				t.Fatal("exchange did not finish after session revocation")
			}
			var count int64
			require.NoError(t, f.db.Model(&model.Token{}).Count(&count).Error)
			if existing {
				assert.EqualValues(t, 2, count, "the canvas and text tokens from the earlier link remain")
			} else {
				assert.Zero(t, count)
			}
		})
	}
}
