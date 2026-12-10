package canvaslink

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	testOrigin      = "https://console.example"
	testRedirectURI = "https://canvas.example/api/auth/callback"
	testSiteURL     = "https://canvas.example"
	testSecret      = "primary-shared-secret-0123456789abcdef"
	testNextSecret  = "rotated-shared-secret-0123456789abcdef"
	testState       = "state-0123456789abcdef"
)

type linkFixture struct {
	t       *testing.T
	db      *gorm.DB
	engine  *gin.Engine
	user    *model.User
	refresh string
	access  string
}

// enabledEnv is the minimal valid CANVAS_LINK_* contract for an enabled module.
func enabledEnv() map[string]string {
	return map[string]string{
		"CANVAS_LINK_ENABLED":       "true",
		"CANVAS_LINK_SECRET":        testSecret + "," + testNextSecret,
		"CANVAS_LINK_REDIRECT_URIS": testRedirectURI,
		"CANVAS_LINK_SITE_URL":      testSiteURL,
	}
}

// openLinkTestDB requires an isolated PostgreSQL schema on a disposable
// loopback server. There is no SQLite fallback for authentication concurrency.
func openLinkTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("TEST_MODEL_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL TEST_POSTGRES_DSN")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, parsed.Scheme)
	ip := net.ParseIP(parsed.Hostname())
	require.True(t, ip != nil && ip.IsLoopback(), "TEST_POSTGRES_DSN must point at a loopback test server")
	admin, err := gorm.Open(postgres.Open(parsed.String()), &gorm.Config{})
	require.NoError(t, err)
	var version int
	require.NoError(t, admin.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Contains(t, []int{180006, 180007, 190000}, version, "requires a supported disposable PostgreSQL fixture")
	adminConn, err := admin.DB()
	require.NoError(t, err)
	schema := fmt.Sprintf("canvas_link_%d", time.Now().UnixNano())
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: parsed.String(), PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		conn, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, conn.Close())
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminConn.Close())
	})
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	return db
}

// newLinkFixture wires the module onto the real host route scopes with an
// isolated database, one signed-in member and explicit global settings.
func newLinkFixture(t *testing.T, env map[string]string) *linkFixture {
	t.Helper()
	for _, key := range []string{"CANVAS_LINK_ENABLED", "CANVAS_LINK_SECRET", "CANVAS_LINK_REDIRECT_URIS", "CANVAS_LINK_SITE_URL", "CANVAS_LINK_ALLOWED_GROUPS", "CANVAS_LINK_TOKEN_NAME", "CANVAS_LINK_CODE_TTL_SECONDS"} {
		t.Setenv(key, env[key])
	}
	previousDB, previousLogDB := model.DB, model.LOG_DB
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousSecret := common.RedisEnabled, common.SessionSecret
	previousSecure, previousTrusted := common.SessionCookieSecure, common.SessionCookieTrustedURLs
	previousGlobalLimit, previousCriticalLimit := common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable
	previousMaster, previousMaxTokens := common.IsMasterNode, operation_setting.GetTokenSetting().MaxUserTokens
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled, common.SessionSecret = previousRedis, previousSecret
		common.SessionCookieSecure, common.SessionCookieTrustedURLs = previousSecure, previousTrusted
		common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable = previousGlobalLimit, previousCriticalLimit
		common.IsMasterNode = previousMaster
		operation_setting.GetTokenSetting().MaxUserTokens = previousMaxTokens
	})

	db := openLinkTestDB(t)
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "canvas-link-test-session-secret"
	// Production secure-cookie mode enables the host origin guard.
	common.SessionCookieSecure, common.SessionCookieTrustedURLs = true, nil
	common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable = false, false
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	require.NoError(t, db.AutoMigrate(
		&model.Option{}, &model.User{}, &model.UserSession{}, &model.UserAccessToken{}, &model.AgentInvitation{},
		&model.Token{}, &model.Channel{}, &model.Ability{}, &model.SubscriptionPlan{}, &model.AuditLog{},
		&model.SystemTask{}, &model.SystemSyncTopic{},
		&Code{}, &Binding{}, &TextBinding{},
	))

	user := &model.User{
		Username: "canvas-member", Password: "unused-password", DisplayName: "Canvas Member",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
		AffCode: "canvas-member",
	}
	require.NoError(t, db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "canvas-link-test")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	scopes := router.SetApiRouter(engine)
	reg := extension.NewRegistry()
	require.NoError(t, Register(reg))
	require.NoError(t, reg.Freeze())
	require.NoError(t, reg.ApplyRoutesWithScopes(scopes, extension.PriorityBeforePlugin))
	return &linkFixture{t: t, db: db, engine: engine, user: user, refresh: bundle.RefreshToken, access: bundle.AccessToken}
}

// browserRequest sends a same-origin console request carrying the refresh
// cookie, as the console page does.
func (f *linkFixture) browserRequest(method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, testOrigin+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", testOrigin)
	request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: f.refresh})
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

func (f *linkFixture) authorize(redirectURI, state string) *httptest.ResponseRecorder {
	body, err := common.Marshal(map[string]string{"redirect_uri": redirectURI, "state": state})
	require.NoError(f.t, err)
	return f.browserRequest(http.MethodPost, "/api/user/auth/canvas-link/authorize", string(body))
}

// issueCode runs the real authorize endpoint and returns the raw code.
func (f *linkFixture) issueCode() string {
	recorder := f.authorize(testRedirectURI, testState)
	require.Equal(f.t, http.StatusOK, recorder.Code, recorder.Body.String())
	var payload struct {
		Data struct {
			RedirectTo string `json:"redirect_to"`
		} `json:"data"`
	}
	require.NoError(f.t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	parsed, err := url.Parse(payload.Data.RedirectTo)
	require.NoError(f.t, err)
	code := parsed.Query().Get("code")
	require.NotEmpty(f.t, code)
	return code
}

func (f *linkFixture) exchange(secret, code, redirectURI string) *httptest.ResponseRecorder {
	body, err := common.Marshal(map[string]string{"code": code, "redirect_uri": redirectURI})
	require.NoError(f.t, err)
	request := httptest.NewRequest(http.MethodPost, "/api/canvas-link/exchange", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if secret != "" {
		request.Header.Set(secretHeader, secret)
	}
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

type contractResponse struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		RedirectTo string `json:"redirect_to"`
		Enabled    bool   `json:"enabled"`
		Allowed    bool   `json:"allowed"`
		SiteURL    string `json:"site_url"`
		User       struct {
			Id          int    `json:"id"`
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
			Group       string `json:"group"`
			Role        int    `json:"role"`
		} `json:"user"`
		Token struct {
			Id   int    `json:"id"`
			Name string `json:"name"`
			Key  string `json:"key"`
		} `json:"token"`
		TextToken *struct {
			Id     int      `json:"id"`
			Name   string   `json:"name"`
			Key    string   `json:"key"`
			Models []string `json:"models"`
		} `json:"text_token"`
	} `json:"data"`
}

func decodeContract(t *testing.T, recorder *httptest.ResponseRecorder) contractResponse {
	t.Helper()
	var payload contractResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload), recorder.Body.String())
	return payload
}

func (f *linkFixture) auditActions() []model.AuditLog {
	var rows []model.AuditLog
	require.NoError(f.t, f.db.Order("id").Find(&rows).Error)
	return rows
}

// configure publishes a database configuration derived from the fixture
// environment, as an admin save on any node would.
func (f *linkFixture) configure(change func(cfg *Config)) {
	f.t.Helper()
	cfg, err := LoadConfig()
	require.NoError(f.t, err)
	change(&cfg)
	require.NoError(f.t, cfg.normalize(cfg.redirects()))
	raw, err := encodeConfig(cfg)
	require.NoError(f.t, err)
	common.OptionMapRWMutex.Lock()
	common.OptionMap[configOptionKey] = raw
	common.OptionMapRWMutex.Unlock()
}

// auditParams decodes the operation params of a stored audit event.
func auditParams(t *testing.T, row model.AuditLog) map[string]any {
	t.Helper()
	require.NotNil(t, row.Other.Op)
	encoded, err := common.Marshal(row.Other.Op.Params)
	require.NoError(t, err)
	params := map[string]any{}
	require.NoError(t, common.Unmarshal(encoded, &params))
	return params
}

// exchangeAuditParams returns the params of the latest exchange audit event.
func (f *linkFixture) exchangeAuditParams() map[string]any {
	f.t.Helper()
	var row model.AuditLog
	require.NoError(f.t, f.db.Where("action = ?", "canvas_link.exchange").Order("id DESC").First(&row).Error)
	return auditParams(f.t, row)
}
