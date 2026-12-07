package middleware

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const groupSnapshotConsumerChild = "NEWAPI_TEST_GROUP_SNAPSHOT_CONSUMERS"

// Keep the unexported group-runtime singleton and rate limiter isolated from
// other middleware tests. This child uses its own schema in the owned PG DB.
func TestGroupConfigSnapshotConsumersPostgres(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires isolated loopback PostgreSQL 18.6/18.7")
	}
	if os.Getenv(groupSnapshotConsumerChild) != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGroupConfigSnapshotConsumersPostgres$", "-test.v")
		child.Env = append(os.Environ(), groupSnapshotConsumerChild+"=1")
		child.WaitDelay = 2 * time.Second
		output, err := child.CombinedOutput()
		t.Logf("group snapshot consumers:\n%s", output)
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
		require.NotContains(t, string(output), "--- SKIP:")
		return
	}
	u, err := url.Parse(os.Getenv("TEST_SERVICE_POSTGRES_DSN"))
	require.NoError(t, err)
	require.Equal(t, "postgres", u.Scheme)
	require.True(t, net.ParseIP(u.Hostname()).IsLoopback())
	admin, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	pool, err := admin.DB()
	require.NoError(t, err)
	schema := "group_snapshot_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, pool.Close())
	})
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	owned, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, owned.Close()) })
	var version string
	require.NoError(t, db.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Contains(t, []string{"180006", "180007"}, version)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.User{}, &model.Token{},
		&model.Channel{}, &model.Ability{}, &model.SubscriptionPlan{}))
	require.NoError(t, db.Create(&model.Option{Key: "GroupRatio", Value: `{"default":1,"selected":2}`}).Error)
	model.DB, model.LOG_DB = db, db
	common.RedisEnabled, common.MemoryCacheEnabled = false, true
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	t.Setenv(model.UserGroupPricingEnabledEnv, "false")
	require.NoError(t, model.InitOptionMapStrict())
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)

	admit := func(t *testing.T) int64 {
		t.Helper()
		guard, err := model.BeginGroupConfigRead(t.Context())
		require.NoError(t, err)
		require.NoError(t, guard.Finish())
		return guard.Version
	}
	rateRequest := func(version int64, userID int, next *int, ctx context.Context) *httptest.ResponseRecorder {
		router := gin.New()
		router.GET("/snapshot", func(c *gin.Context) {
			c.Set(model.GroupConfigVersionContextKey, version)
			c.Set("id", userID)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		}, ModelRequestRateLimit(), func(c *gin.Context) {
			(*next)++
			c.Status(http.StatusNoContent)
		})
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/snapshot", nil).WithContext(ctx))
		return response
	}
	priceContext := func(version int64) (*gin.Context, *relaycommon.RelayInfo) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(model.GroupConfigVersionContextKey, version)
		c.Set("auto_group", "selected")
		return c, &relaycommon.RelayInfo{UserId: 5301, UserGroup: "default", UsingGroup: "default"}
	}

	t.Run("three_readonly_segments_use_three_primary_reads", func(t *testing.T) {
		version := admit(t)
		setting.ModelRequestRateLimitEnabled = false
		queries := 0
		const hook = "count_rate_and_price_snapshot_queries"
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "options" {
				queries++
			}
		}))
		t.Cleanup(func() { _ = db.Callback().Query().Remove(hook) })
		next := 0
		require.Equal(t, http.StatusNoContent, rateRequest(version, 7301, &next, t.Context()).Code)
		require.Equal(t, 1, next)
		c, info := priceContext(version)
		for range 2 {
			ratio, err := helper.HandleGroupRatio(c, info)
			require.NoError(t, err)
			require.Equal(t, float64(2), ratio.GroupRatio)
		}
		require.Equal(t, 3, queries, "rate configuration and both prices retain separate primary Finish checks")
	})
	t.Run("remote_commit_rejects_before_memory_limit_or_handler", func(t *testing.T) {
		version := admit(t)
		setting.ModelRequestRateLimitEnabled = true
		setting.ModelRequestRateLimitDurationMinutes = 1
		setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = 1, 0
		require.NoError(t, setting.UpdateModelRequestRateLimitGroupByJSONString(`{}`))
		// The separate writer has no access to this process's runtime mutex.
		require.NoError(t, db.Exec(`INSERT INTO options (key,value) VALUES ('GroupConfigVersion',?)
			ON CONFLICT (key) DO UPDATE SET value=excluded.value`, strconv.FormatInt(version+1, 10)).Error)
		next := 0
		rejected := rateRequest(version, 7302, &next, t.Context())
		require.Equal(t, http.StatusServiceUnavailable, rejected.Code, rejected.Body.String())
		require.Zero(t, next)
		fresh := admit(t)
		require.Equal(t, http.StatusNoContent, rateRequest(fresh, 7302, &next, t.Context()).Code,
			"the stale request must not spend the only rate-limit slot")
		require.Equal(t, http.StatusTooManyRequests, rateRequest(fresh, 7302, &next, t.Context()).Code)
		require.Equal(t, 1, next)
	})
	t.Run("remote_commit_during_price_discards_calculated_ratio", func(t *testing.T) {
		version := admit(t)
		c, info := priceContext(version)
		calculated := false
		const hook = "change_group_during_price_snapshot"
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "options" {
				calculated = info.UsingGroup == "selected"
				require.NoError(t, admin.Exec("UPDATE "+schema+`.options SET value=? WHERE key='GroupConfigVersion'`,
					strconv.FormatInt(version+1, 10)).Error)
			}
		}))
		t.Cleanup(func() { _ = db.Callback().Query().Remove(hook) })
		ratio, err := helper.HandleGroupRatio(c, info)
		require.True(t, calculated, "the remote commit crosses the read-only calculation, before its final fence")
		require.ErrorIs(t, err, model.ErrGroupConfigChanged)
		require.Zero(t, ratio)
	})
	t.Run("cancellation_reaches_neither_price_result_nor_handler", func(t *testing.T) {
		version := admit(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		next := 0
		require.Equal(t, http.StatusServiceUnavailable, rateRequest(version, 7303, &next, ctx).Code)
		require.Zero(t, next)
		c, info := priceContext(version)
		c.Request = c.Request.WithContext(ctx)
		ratio, err := helper.HandleGroupRatio(c, info)
		require.ErrorIs(t, err, model.ErrGroupConfigChanged)
		require.Zero(t, ratio)
	})
}
