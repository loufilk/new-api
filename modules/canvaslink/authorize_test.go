package canvaslink

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSweepFailuresDoNotBlockAuthorizationOrFloodLogs(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	require.NoError(t, f.db.Create(&Code{CodeHash: hashCode("expired"), UserId: f.user.Id, RedirectURI: testRedirectURI}).Error)
	var logs bytes.Buffer
	previous := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logs
	t.Cleanup(func() { gin.DefaultErrorWriter = previous })
	failSweep := func(tx *gorm.DB) {
		if tx.Statement.Table == (Code{}).TableName() {
			_ = tx.AddError(errors.New("database busy"))
		}
	}
	require.NoError(t, f.db.Callback().Query().Before("gorm:query").Register("test:sweep_lookup", failSweep))
	for range 2 {
		f.issueCode()
	}
	require.NoError(t, f.db.Callback().Query().Remove("test:sweep_lookup"))
	require.NoError(t, f.db.Callback().Delete().Before("gorm:delete").Register("test:sweep_delete", failSweep))
	for range 2 {
		f.issueCode()
	}
	assert.Equal(t, 1, strings.Count(logs.String(), "canvas link expired code sweep lookup failed"))
	assert.Equal(t, 1, strings.Count(logs.String(), "canvas link expired code sweep delete failed"))
	assert.Contains(t, logs.String(), "lookup failed: database busy")
	assert.Contains(t, logs.String(), "delete failed: database busy")
	assert.NotContains(t, logs.String(), testState)
	assert.NotContains(t, logs.String(), testRedirectURI)
	assert.NotContains(t, logs.String(), hashCode("expired"))
}

func TestDisabledModuleAnswersNotFoundOnEveryEndpoint(t *testing.T) {
	f := newLinkFixture(t, map[string]string{})
	for _, recorder := range []*httptest.ResponseRecorder{
		f.browserRequest(http.MethodGet, "/api/user/auth/canvas-link/config", ""),
		f.authorize(testRedirectURI, testState),
		f.exchange(testSecret, "code", testRedirectURI),
	} {
		assert.Equal(t, http.StatusNotFound, recorder.Code)
		assert.Equal(t, "CANVAS_LINK_DISABLED", decodeContract(t, recorder).Code)
		assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")
	}
}

func TestConfigReportsGroupAdmission(t *testing.T) {
	for _, test := range []struct {
		name    string
		groups  string
		allowed bool
	}{
		{name: "all signed-in users", groups: "", allowed: true},
		{name: "member group listed", groups: "vip,default", allowed: true},
		{name: "member group not listed", groups: "vip", allowed: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := enabledEnv()
			env["CANVAS_LINK_ALLOWED_GROUPS"] = test.groups
			f := newLinkFixture(t, env)
			recorder := f.browserRequest(http.MethodGet, "/api/user/auth/canvas-link/config", "")
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			payload := decodeContract(t, recorder)
			assert.True(t, payload.Data.Enabled)
			assert.Equal(t, test.allowed, payload.Data.Allowed)
			assert.Equal(t, testSiteURL, payload.Data.SiteURL)
		})
	}
}

func TestAuthorizeIssuesSingleHashedCodeForAllowlistedRedirect(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	recorder := f.authorize(testRedirectURI, testState)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")

	redirectTo, err := url.Parse(decodeContract(t, recorder).Data.RedirectTo)
	require.NoError(t, err)
	assert.Equal(t, testRedirectURI, redirectTo.Scheme+"://"+redirectTo.Host+redirectTo.Path)
	assert.Equal(t, testState, redirectTo.Query().Get("state"))
	code := redirectTo.Query().Get("code")
	assert.Len(t, code, 43, "32 random bytes in unpadded base64url")

	var stored []Code
	require.NoError(t, f.db.Find(&stored).Error)
	require.Len(t, stored, 1)
	assert.Equal(t, hashCode(code), stored[0].CodeHash, "only the SHA-256 of the code is stored")
	assert.Equal(t, f.user.Id, stored[0].UserId)
	assert.Equal(t, testRedirectURI, stored[0].RedirectURI)
	assert.Equal(t, stored[0].CreatedAt+60, stored[0].ExpiresAt)
	assert.Zero(t, stored[0].UsedAt)

	audits := f.auditActions()
	require.Len(t, audits, 1)
	assert.Equal(t, "canvas_link.authorize", audits[0].Action)
	assert.Equal(t, model.AuditCategorySecurity, audits[0].Category)
	assert.Equal(t, f.user.Id, audits[0].UserId)
	encoded, err := common.Marshal(audits[0])
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), code, "the audit event must not contain the authorization code")
	assert.NotContains(t, string(encoded), stored[0].CodeHash)
}

func TestAuthorizeSweepsLongExpiredCodes(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	now := common.GetTimestamp()
	require.NoError(t, f.db.Create(&[]Code{
		{CodeHash: hashCode("old"), UserId: f.user.Id, RedirectURI: testRedirectURI, ExpiresAt: now - 3601, CreatedAt: now - 3700},
		{CodeHash: hashCode("recent"), UserId: f.user.Id, RedirectURI: testRedirectURI, ExpiresAt: now - 60, CreatedAt: now - 120},
	}).Error)
	f.issueCode()
	var remaining []string
	require.NoError(t, f.db.Model(&Code{}).Pluck("code_hash", &remaining).Error)
	assert.NotContains(t, remaining, hashCode("old"))
	assert.Contains(t, remaining, hashCode("recent"), "codes expired for less than an hour are kept")
	assert.Len(t, remaining, 2)
}

func TestAuthorizeRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name        string
		groups      string
		redirectURI string
		state       string
		wantStatus  int
		wantCode    string
	}{
		{name: "group not allowed", groups: "vip", redirectURI: testRedirectURI, state: testState, wantStatus: http.StatusForbidden, wantCode: "CANVAS_LINK_NOT_ALLOWED"},
		{name: "redirect not allowlisted", redirectURI: "https://evil.example/api/auth/callback", state: testState, wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
		{name: "redirect differs by trailing slash", redirectURI: testRedirectURI + "/", state: testState, wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
		{name: "redirect differs by query", redirectURI: testRedirectURI + "?next=https://evil.example", state: testState, wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
		{name: "state too short", redirectURI: testRedirectURI, state: strings.Repeat("a", 15), wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
		{name: "state too long", redirectURI: testRedirectURI, state: strings.Repeat("a", 129), wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
		{name: "state not url safe", redirectURI: testRedirectURI, state: "state-0123456789+/=", wantStatus: http.StatusBadRequest, wantCode: "CANVAS_LINK_INVALID_REQUEST"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := enabledEnv()
			env["CANVAS_LINK_ALLOWED_GROUPS"] = test.groups
			f := newLinkFixture(t, env)
			recorder := f.authorize(test.redirectURI, test.state)
			assert.Equal(t, test.wantStatus, recorder.Code)
			assert.Equal(t, test.wantCode, decodeContract(t, recorder).Code)
			var count int64
			require.NoError(t, f.db.Model(&Code{}).Count(&count).Error)
			assert.Zero(t, count, "a rejected request must not issue a code")
		})
	}
}

// TestAuthorizeRequiresBrowserSessionCookie protects the scope: bearer access
// tokens and personal access tokens cannot mint a code.
func TestAuthorizeRequiresBrowserSessionCookie(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + suffix
	token := model.UserAccessToken{Name: "canvas", TokenHash: model.AccessTokenFingerprint(pat), TokenHint: model.AccessTokenHint(pat)}
	require.NoError(t, token.SetScopes([]string{"profile:read", "token:create", "token:read"}))
	require.NoError(t, model.CreateUserAccessToken(f.user.Id, &token, service.AccessTokenMaxPerUser))

	body := `{"redirect_uri":"` + testRedirectURI + `","state":"` + testState + `"}`
	for name, bearer := range map[string]string{"dashboard access token": f.access, "personal access token": pat} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, testOrigin+"/api/user/auth/canvas-link/authorize", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", testOrigin)
			request.Header.Set("Authorization", "Bearer "+bearer)
			recorder := httptest.NewRecorder()
			f.engine.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
			assert.Equal(t, "AUTH_UNAUTHORIZED", decodeContract(t, recorder).Code)
		})
	}
	t.Run("foreign origin with cookie", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, testOrigin+"/api/user/auth/canvas-link/authorize", strings.NewReader(body))
		request.Header.Set("Origin", "https://canvas.example")
		request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: f.refresh})
		recorder := httptest.NewRecorder()
		f.engine.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Equal(t, "AUTH_ORIGIN_FORBIDDEN", decodeContract(t, recorder).Code)
	})
	var count int64
	require.NoError(t, f.db.Model(&Code{}).Count(&count).Error)
	assert.Zero(t, count)
}
