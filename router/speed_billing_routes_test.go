package router

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestSpeedBillingRoutesRequireAdminAndExplicitScope(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires owned PostgreSQL TEST_POSTGRES_DSN")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
	schema := "speed_routes_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: parsed.String(), PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldLimit := common.RedisEnabled, common.MemoryCacheEnabled, common.CriticalRateLimitEnable
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled, common.MemoryCacheEnabled, common.CriticalRateLimitEnable = false, false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.CriticalRateLimitEnable = oldRedis, oldMemory, oldLimit
		require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, pool.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.Option{}, &model.SystemInstance{}))
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)
	for _, test := range []struct {
		name, method, path, scope string
		role, want                int
	}{
		{"guest", http.MethodGet, "/api/billing/speed/status", "", 0, http.StatusUnauthorized},
		{"member", http.MethodGet, "/api/billing/speed/status", "billing:read", common.RoleCommonUser, http.StatusForbidden},
		{"wrong scope", http.MethodGet, "/api/billing/speed/status", "profile:read", common.RoleAdminUser, http.StatusForbidden},
		{"admin reader", http.MethodGet, "/api/billing/speed/status", "billing:read", common.RoleAdminUser, http.StatusOK},
		{"reader cannot replay", http.MethodPost, "/api/billing/speed/dead-letters/1-0/replay", "billing:read", common.RoleAdminUser, http.StatusForbidden},
		{"member cannot replay", http.MethodPost, "/api/billing/speed/dead-letters/1-0/replay", "billing:write", common.RoleCommonUser, http.StatusForbidden},
		{"admin cannot read mode control", http.MethodGet, "/api/billing/speed/mode", "billing:read", common.RoleAdminUser, http.StatusForbidden},
		{"admin cannot change mode", http.MethodPut, "/api/billing/speed/mode", "billing:write", common.RoleAdminUser, http.StatusForbidden},
		{"root reader can inspect mode", http.MethodGet, "/api/billing/speed/mode", "billing:read", common.RoleRootUser, http.StatusOK},
		{"root reader cannot change mode", http.MethodPut, "/api/billing/speed/mode", "billing:read", common.RoleRootUser, http.StatusForbidden},
		{"root writer must supply valid json", http.MethodPut, "/api/billing/speed/mode", "billing:write", common.RoleRootUser, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := ""
			if test.role != 0 {
				user := model.User{Username: test.name, AffCode: strings.ReplaceAll(uuid.NewString(), "-", ""), Role: test.role, Status: common.UserStatusEnabled, Group: "default"}
				require.NoError(t, db.Create(&user).Error)
				raw = model.AccessTokenPrefix + strings.ReplaceAll(uuid.NewString(), "-", "")
				seedRouteScopedToken(t, db, user.Id, raw, test.scope)
			}
			response := performReferralRouteRequest(engine, test.method, test.path, "", raw)
			assert.Equal(t, test.want, response.Code, response.Body.String())
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		})
	}
}
