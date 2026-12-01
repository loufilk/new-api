package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sessionRelayObserved struct {
	Path       string
	RequestURI string
	Group      string
	TokenGroup string
	TokenID    int
	Session    bool
}

type sessionRelayErrorPayload struct {
	Error struct {
		Message string          `json:"message"`
		Code    types.ErrorCode `json:"code"`
	} `json:"error"`
}

// runSessionRelay stands in for UserAuth by writing the context a signed-in
// dashboard session produces, then runs SessionRelay in front of a handler
// that records what the relay pipeline would see.
func runSessionRelay(t *testing.T, method, path, group string, quota int, accessToken bool) (*httptest.ResponseRecorder, *sessionRelayObserved) {
	t.Helper()
	setupDashboardAuthMiddlewareTest(t)
	previousGroups := setting.UserUsableGroups2JSONString()
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","video":"Video"}`))
	t.Cleanup(func() { _ = setting.UpdateUserUsableGroupsByJSONString(previousGroups) })
	user := model.User{Id: 3101, Username: "session-relay-user", Password: "password", Group: "default", Status: common.UserStatusEnabled, Quota: quota}
	require.NoError(t, model.DB.Create(&user).Error)

	var observed *sessionRelayObserved
	router := gin.New()
	routePath, _, _ := strings.Cut(path, "?")
	router.Handle(method, strings.Replace(routePath, "task_1", ":task_id", 1), func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("use_access_token", accessToken)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, user.Group)
	}, SessionRelay(), func(c *gin.Context) {
		observed = &sessionRelayObserved{
			Path:       c.Request.URL.Path,
			RequestURI: c.Request.RequestURI,
			Group:      common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
			TokenGroup: common.GetContextKeyString(c, constant.ContextKeyTokenGroup),
			TokenID:    c.GetInt("token_id"),
			Session:    common.GetContextKeyBool(c, constant.ContextKeySessionRelay),
		}
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(method, path, strings.NewReader(`{"model":"m"}`))
	if group != "" {
		request.Header.Set(SessionRelayGroupHeader, group)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder, observed
}

func decodeSessionRelayError(t *testing.T, recorder *httptest.ResponseRecorder) sessionRelayErrorPayload {
	t.Helper()
	var payload sessionRelayErrorPayload
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	return payload
}

func TestSessionRelayEntersTheRelayAsAWalletOnlyRequest(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		group     string
		wantPath  string
		wantURI   string
		wantGroup string
	}{
		{name: "account group by default", path: "/pg/images/generations", wantPath: "/v1/images/generations", wantURI: "/v1/images/generations", wantGroup: "default"},
		{name: "usable group chosen by the caller", path: "/pg/videos", group: "video", wantPath: "/v1/videos", wantURI: "/v1/videos", wantGroup: "video"},
		{name: "query string is kept", path: "/pg/videos?async=true&n=2", wantPath: "/v1/videos", wantURI: "/v1/videos?async=true&n=2", wantGroup: "default"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder, observed := runSessionRelay(t, http.MethodPost, test.path, test.group, 1000, false)

			require.Equal(t, http.StatusNoContent, recorder.Code)
			require.NotNil(t, observed)
			assert.Equal(t, test.wantPath, observed.Path)
			assert.Equal(t, test.wantURI, observed.RequestURI)
			assert.Equal(t, test.wantGroup, observed.Group)
			assert.Equal(t, test.wantGroup, observed.TokenGroup)
			assert.Zero(t, observed.TokenID)
			assert.True(t, observed.Session)
		})
	}
}

func TestSessionRelayRejectsAGroupTheAccountCannotUse(t *testing.T) {
	recorder, observed := runSessionRelay(t, http.MethodPost, "/pg/images/generations", "vip-only", 1000, false)

	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Nil(t, observed)
}

func TestSessionRelayRejectsPersonalAccessTokens(t *testing.T) {
	recorder, observed := runSessionRelay(t, http.MethodPost, "/pg/images/generations", "", 1000, true)

	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Equal(t, types.ErrorCodeAccessDenied, decodeSessionRelayError(t, recorder).Error.Code)
	assert.Nil(t, observed)
}

func TestSessionRelayRequiresBalanceToSubmitButNotToReadResults(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		quota      int
		wantStatus int
	}{
		{name: "empty wallet cannot submit", method: http.MethodPost, path: "/pg/videos", quota: 0, wantStatus: http.StatusForbidden},
		{name: "negative wallet cannot submit", method: http.MethodPost, path: "/pg/images/edits", quota: -5, wantStatus: http.StatusForbidden},
		{name: "empty wallet still reads its task", method: http.MethodGet, path: "/pg/videos/task_1", quota: 0, wantStatus: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder, observed := runSessionRelay(t, test.method, test.path, "", test.quota, false)

			require.Equal(t, test.wantStatus, recorder.Code)
			if test.wantStatus == http.StatusForbidden {
				assert.Equal(t, types.ErrorCodeInsufficientUserQuota, decodeSessionRelayError(t, recorder).Error.Code)
				assert.Nil(t, observed)
				return
			}
			require.NotNil(t, observed)
			assert.Equal(t, "/v1/videos/task_1", observed.Path)
		})
	}
}
