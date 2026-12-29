package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tokenGroupRoutesRouter relays chat requests for one key whose "shared" model
// belongs to "vip" and whose other models come from "default".
func tokenGroupRoutesRouter(t *testing.T, routes model.TokenGroupRoutes) *gin.Engine {
	t.Helper()
	require.NoError(t, i18n.Init())
	setupOriginTaskDB(t)
	t.Setenv("LOG_SQL_DSN", "")
	// Shares the main database and initializes its quoted column names.
	require.NoError(t, model.InitLogDB())
	usable, ratios, memoryCache := setting.UserUsableGroups2JSONString(), ratio_setting.GroupRatio2JSONString(), common.MemoryCacheEnabled
	t.Cleanup(func() {
		common.MemoryCacheEnabled = memoryCache
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usable))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(ratios))
	})
	common.MemoryCacheEnabled = false
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))
	for group, models := range map[string][]string{"default": {"shared", "plain"}, "vip": {"shared"}} {
		channel := &model.Channel{Name: group, Key: "synthetic-" + group, Status: common.ChannelStatusEnabled, Type: constant.ChannelTypeOpenAI, Models: strings.Join(models, ","), Group: model.ChannelGroupList(group)}
		require.NoError(t, model.DB.Create(channel).Error)
		for _, name := range models {
			require.NoError(t, model.DB.Create(&model.Ability{Group: group, Model: name, ChannelId: channel.Id, Enabled: true}).Error)
		}
	}
	token := &model.Token{Id: 9, UserId: 7300000 + int(modelRateLimitTestUsers.Add(1)), Key: "synthetic-routes", UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, token.SetGroupRoutes(routes))

	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Set("id", token.UserId)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, token.Group)
		if SetupContextForToken(c, token) != nil {
			c.Abort()
		}
	}, ModelRequestRateLimit(), Distribute(), func(c *gin.Context) {
		c.Header("X-Test-Group", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
		c.Header("X-Test-Channel", common.GetContextKeyString(c, constant.ContextKeyChannelName))
		c.Status(http.StatusOK)
	})
	return router
}

func requestGroupRoutesModel(router *gin.Engine, name string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"`+name+`"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestDistributeSendsEachModelToItsGroup(t *testing.T) {
	router := tokenGroupRoutesRouter(t, model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}})
	for name, group := range map[string]string{"shared": "vip", "plain": "default"} {
		response := requestGroupRoutesModel(router, name)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, group, response.Header().Get("X-Test-Group"), name)
		assert.Equal(t, group, response.Header().Get("X-Test-Channel"), name)
	}
	unknown := requestGroupRoutesModel(router, "unknown")
	assert.Contains(t, unknown.Body.String(), "model_not_available_in_group")

	// The assigned group is down. "default" serves the model at another price.
	require.NoError(t, model.DB.Model(&model.Ability{}).Where(map[string]any{"group": "vip"}).Update("enabled", false).Error)
	assert.Equal(t, http.StatusServiceUnavailable, requestGroupRoutesModel(router, "shared").Code)
}

func TestDistributeRefusesModelsOutsideTheKey(t *testing.T) {
	router := tokenGroupRoutesRouter(t, model.TokenGroupRoutes{{Group: "vip", Models: []string{"shared"}}})
	assert.Equal(t, http.StatusOK, requestGroupRoutesModel(router, "shared").Code)
	assert.Equal(t, http.StatusForbidden, requestGroupRoutesModel(router, "plain").Code)

	// The account lost every group of the key.
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	assert.Equal(t, http.StatusForbidden, requestGroupRoutesModel(router, "shared").Code)
}

func TestModelRateLimitFollowsTheGroupOfTheRequestedModel(t *testing.T) {
	enabled, duration, count, success, groups := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes, setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount, setting.ModelRequestRateLimitGroup
	redisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes, setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount, setting.ModelRequestRateLimitGroup = enabled, duration, count, success, groups
		common.RedisEnabled = redisEnabled
	})
	router := tokenGroupRoutesRouter(t, model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}})
	common.RedisEnabled = false
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
	setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = 0, 1000
	setting.ModelRequestRateLimitGroup = map[string][2]int{"vip": {1, 1000}}

	assert.Equal(t, http.StatusOK, requestGroupRoutesModel(router, "shared").Code)
	assert.Equal(t, http.StatusTooManyRequests, requestGroupRoutesModel(router, "shared").Code)
	assert.Equal(t, http.StatusOK, requestGroupRoutesModel(router, "plain").Code, "another group of the same key keeps its own limit")
}
