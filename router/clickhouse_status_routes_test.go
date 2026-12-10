package router

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const clickHouseStatusRoute = "/api/option/clickhouse/status"

func TestClickHouseStatusRouteRequiresInteractiveSession(t *testing.T) {
	rule, ok := middleware.AccessTokenRouteRule(http.MethodGet + " " + clickHouseStatusRoute)
	require.True(t, ok)
	require.Equal(t, "session", rule.Kind())
	require.Empty(t, rule.Scope())
}

func TestClickHouseStatusRouteRootOnlyOnPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires owned PostgreSQL TEST_POSTGRES_DSN")
	}
	target, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, target.Scheme)
	require.True(t, net.ParseIP(target.Hostname()).IsLoopback())
	schema := "ch_status_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	query := target.Query()
	for _, key := range []string{"host", "hostaddr", "service"} {
		require.False(t, query.Has(key), "test DSN must use the literal loopback authority")
	}
	query.Set("search_path", schema)
	target.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: target.String(), PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })

	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldLimit := common.RedisEnabled, common.MemoryCacheEnabled, common.GlobalApiRateLimitEnable
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.GlobalApiRateLimitEnable = oldRedis, oldMemory, oldLimit
	})
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled, common.MemoryCacheEnabled, common.GlobalApiRateLimitEnable = false, false, false
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.Option{}, &model.SystemInstance{}))

	makeUser := func(name string, role int) model.User {
		user := model.User{Username: name, AffCode: strings.ReplaceAll(uuid.NewString(), "-", ""), Role: role,
			Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
		require.NoError(t, db.Create(&user).Error)
		return user
	}
	makeSession := func(user model.User) string {
		bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "clickhouse-status-test")
		require.NoError(t, err)
		return bundle.AccessToken
	}
	member := makeUser("ch-member", common.RoleCommonUser)
	admin := makeUser("ch-admin", common.RoleAdminUser)
	root := makeUser("ch-root", common.RoleRootUser)
	legacyPAT := strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, db.Model(&root).UpdateColumn("access_token", legacyPAT).Error)
	legacyStatus, legacyCode := http.StatusForbidden, "AUTH_SESSION_REQUIRED"
	if model.LegacyAccessTokensRetired(common.GetTimestamp()) {
		legacyStatus, legacyCode = http.StatusUnauthorized, "ACCESS_TOKEN_LEGACY_RETIRED"
	}
	scopedPAT := model.AccessTokenPrefix + strings.ReplaceAll(uuid.NewString(), "-", "")
	seedRouteScopedToken(t, db, root.Id, scopedPAT, "option:read")

	engine := gin.New()
	SetApiRouter(engine)
	for _, route := range engine.Routes() {
		if route.Path == clickHouseStatusRoute {
			require.Equal(t, http.MethodGet, route.Method)
		}
	}
	for _, tc := range []struct {
		name  string
		token string
		want  int
		code  string
	}{
		{"guest", "", http.StatusUnauthorized, ""},
		{"member session", makeSession(member), http.StatusForbidden, "AUTH_INSUFFICIENT_PRIVILEGE"},
		{"admin session", makeSession(admin), http.StatusForbidden, "AUTH_INSUFFICIENT_PRIVILEGE"},
		{"root scoped PAT", scopedPAT, http.StatusForbidden, "AUTH_SESSION_REQUIRED"},
		{"root legacy PAT", legacyPAT, legacyStatus, legacyCode},
		{"root dashboard session", makeSession(root), http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := performReferralRouteRequest(engine, http.MethodGet, clickHouseStatusRoute, "", tc.token)
			require.Equal(t, tc.want, response.Code, response.Body.String())
			require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
			if tc.code != "" {
				require.Contains(t, response.Body.String(), tc.code)
			}
			if tc.want == http.StatusOK {
				require.Contains(t, response.Body.String(), `"connection_state":"not_configured"`)
			} else {
				require.NotContains(t, response.Body.String(), `"display_logs"`)
			}
		})
	}
}
