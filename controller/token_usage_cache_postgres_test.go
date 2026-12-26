package controller

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenUsageCurrentCountersPostgresRedis(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" || os.Getenv("TEST_POSTGRES_DSN") == "" || os.Getenv("TEST_AUTH_REDIS_DSN") == "" {
		t.Skip("requires owned PostgreSQL18.6 and Redis cache fixtures")
	}
	for _, allow := range []bool{false, true} {
		name := "key_counters_only"
		if allow {
			name = "key_and_user_counters"
		}
		t.Run(name, func(t *testing.T) {
			db := setupTokenControllerTestDB(t)
			require.NoError(t, i18n.Init())
			options, err := redis.ParseURL(os.Getenv("TEST_AUTH_REDIS_DSN"))
			require.NoError(t, err)
			host, _, err := net.SplitHostPort(options.Addr)
			require.NoError(t, err)
			require.True(t, net.ParseIP(host).IsLoopback())
			options.ContextTimeoutEnabled = true
			options.ReadTimeout, options.WriteTimeout, options.DialTimeout = time.Second, time.Second, time.Second
			options.MaxRetries = -1
			rdb := redis.NewClient(options)
			t.Cleanup(func() { require.NoError(t, rdb.Close()) })
			info, err := rdb.InfoMap(t.Context(), "server").Result()
			require.NoError(t, err)
			require.Contains(t, []string{"8.8.0", "8.10.3"}, info["Server"]["redis_version"])
			size, err := rdb.DBSize(t.Context()).Result()
			require.NoError(t, err)
			require.Zero(t, size, "fixture Redis database must start empty")
			previousRDB, previousEnabled := common.RDB, common.RedisEnabled
			common.RDB, common.RedisEnabled = rdb, true
			t.Cleanup(func() {
				require.NoError(t, rdb.FlushDB(context.Background()).Err())
				common.RDB, common.RedisEnabled = previousRDB, previousEnabled
			})
			user := model.User{Username: "usage-cache-owner", Password: "synthetic-only", AffCode: "usage-cache-owner",
				Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, CacheRevision: 1, Quota: 1000}
			require.NoError(t, db.Create(&user).Error)
			ips := "127.0.0.0/8"
			token := model.Token{UserId: user.Id, Key: "usagecachetoken1234", Name: "usage-cache", Status: common.TokenStatusEnabled,
				DailyQuota: 200, ExpiredTime: -1, RemainQuota: 100, UsedQuota: 7, CacheRevision: 1, Group: "default", AllowIps: &ips, AllowUserQuotaQuery: allow}
			require.NoError(t, db.Create(&token).Error)
			cached, err := model.GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			require.Equal(t, 7, cached.UsedQuota)
			_, err = model.GetUserCache(user.Id)
			require.NoError(t, err)
			// The display-only projection has committed newer counters while
			// the unchanged identity/permission/remaining-quota cache stays hot.
			require.NoError(t, db.Model(&token).Update("used_quota", 42).Error)
			require.NoError(t, db.Model(&user).Updates(map[string]any{"used_quota": 35, "request_count": 1}).Error)
			cached, err = model.GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			require.Equal(t, 7, cached.UsedQuota)
			require.Equal(t, 200, cached.DailyQuota)
			require.NoError(t, db.Create(&model.TokenDailyUsage{TokenID: token.Id, DayStart: model.TokenQuotaDay(common.GetTimestamp()), Used: 24}).Error)

			router := gin.New()
			require.NoError(t, router.SetTrustedProxies(nil))
			router.GET("/api/usage/token/", middleware.TokenAuthReadOnly(), GetTokenUsage)
			request := httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
			request.Header.Set("Authorization", "Bearer sk-"+token.Key)
			request.RemoteAddr = "127.0.0.1:1234"
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			var result struct {
				Code bool `json:"code"`
				Data struct {
					DailyUsed int            `json:"daily_used_quota"`
					Limit     int            `json:"daily_quota"`
					Used      int            `json:"total_used"`
					Remaining int            `json:"total_available"`
					Granted   int            `json:"total_granted"`
					UserQuota map[string]int `json:"user_quota"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
			assert.True(t, result.Code)
			assert.Equal(t, 42, result.Data.Used)
			assert.Equal(t, 200, result.Data.Limit)
			assert.Equal(t, 24, result.Data.DailyUsed)
			assert.Equal(t, 100, result.Data.Remaining)
			assert.Equal(t, 142, result.Data.Granted)
			if allow {
				assert.Equal(t, map[string]int{"total_available": 1000, "total_used": 35}, result.Data.UserQuota)
			} else {
				assert.Nil(t, result.Data.UserQuota)
			}

			request = httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
			request.Header.Set("Authorization", "Bearer sk-"+token.Key)
			request.RemoteAddr = "192.0.2.1:1234"
			recorder = httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
			assert.NotContains(t, recorder.Body.String(), "total_used")
		})
	}
}
