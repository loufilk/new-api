package console

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// openWebPageSite serves a site with one public model and one model that only a
// customer's own group can use.
func openWebPageSite(t *testing.T, navModules string) func(method, target string) *httptest.ResponseRecorder {
	t.Helper()
	previousDB, previousLogDB, previousRedis := model.DB, model.LOG_DB, common.RedisEnabled
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousGroups, previousRatios := setting.UserUsableGroups2JSONString(), ratio_setting.GroupRatio2JSONString()
	previousAutoGroups := setting.AutoGroups2JsonString()
	previousAddress, previousName := system_setting.ServerAddress, common.SystemName
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{"HeaderNavModules": navModules}
	common.OptionMapRWMutex.Unlock()

	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "-")+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	model.DB, model.LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.Option{}))
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = previousDB, previousLogDB, previousRedis
		common.SetDatabaseTypes(previousMainType, previousLogType)
		assert.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
		assert.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		assert.NoError(t, setting.UpdateAutoGroupsByJsonString(previousAutoGroups))
		system_setting.ServerAddress, common.SystemName = previousAddress, previousName
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		model.InvalidatePricingCache()
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	// Initialize the group's version before the first anonymous catalog read,
	// even when no pricing test has run in this process.
	require.NoError(t, model.LoadOptionsFromDatabase())
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"seo-public":"Public"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"seo-public":0.6,"seo-private":0.3}`))
	for i, item := range []struct{ group, name string }{{"seo-public", "vendor/open-model"}, {"seo-private", "secret-model"}} {
		channel := model.Channel{Id: 9100 + i, Name: "fixture", Key: "fixture", Status: common.ChannelStatusEnabled, Group: model.ChannelGroupList(item.group), Models: item.name}
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, db.Create(&model.Ability{Group: item.group, Model: item.name, ChannelId: channel.Id, Enabled: true}).Error)
	}
	model.InvalidatePricingCache()
	system_setting.ServerAddress, common.SystemName = "https://site.example", `Fixture "API"`

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	require.NoError(t, registerLlmsRoutes(engine))
	shell, err := os.ReadFile("../../../web/index.html")
	require.NoError(t, err)
	engine.NoRoute(func(c *gin.Context) { ServeWebPage(c, shell) })
	return func(method, target string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(method, "https://mirror.example"+target, nil))
		return recorder
	}
}

func firstGroup(t *testing.T, pattern, text string) string {
	t.Helper()
	match := regexp.MustCompile(pattern).FindStringSubmatch(text)
	require.NotNil(t, match, pattern)
	return match[1]
}

func TestPublicPagesDescribeThemselvesToSearchEngines(t *testing.T) {
	open := openWebPageSite(t, "")
	for _, tc := range []struct{ target, title, canonical, text string }{
		{"/pricing", "大模型 API 价格表", "/pricing", `<a href="/pricing/vendor%2Fopen-model">vendor/open-model</a>`},
		{"/pricing/?aff=abc", "大模型 API 价格表", "/pricing", "共 1 个模型"},
		{"/pricing/vendor%2Fopen-model", "vendor/open-model API 价格与接入", "/pricing/vendor%2Fopen-model", "<li>×0.6</li>"},
		{"/help", "接入文档", "/help", `<a href="/help/guides/claude-code">`},
		{"/help/guides/claude-code", "接入 Claude Code", "/help/guides/claude-code", "https://site.example/v1/messages"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			response := open(http.MethodGet, tc.target)
			body := response.Body.String()
			require.Equal(t, http.StatusOK, response.Code)
			assert.Empty(t, response.Header().Get("X-Robots-Tag"))
			title := firstGroup(t, `<title>(.*?)</title>`, body)
			assert.Contains(t, title, tc.title)
			assert.Contains(t, title, "Fixture &#34;API&#34;")
			assert.Equal(t, title, firstGroup(t, `<meta property="og:title" content="([^"]*)"`, body))
			assert.Equal(t, "https://site.example"+tc.canonical, firstGroup(t, `<link rel="canonical" href="([^"]*)"`, body))
			assert.Contains(t, firstGroup(t, `(?s)<noscript>(.*?)</noscript>`, body), tc.text)
			assert.Contains(t, body, `<html lang="zh-CN"`)
			assert.NotContains(t, body, "Unified AI API gateway")
			assert.NotContains(t, body, "{{BASE_URL}}")
			assert.NotContains(t, body, "secret-model")
		})
	}
}

func TestConsoleAndUnknownAddressesStayOutOfSearchResults(t *testing.T) {
	open := openWebPageSite(t, "")
	for _, tc := range []struct {
		target string
		status int
	}{
		{"/dashboard/overview", http.StatusOK},
		{"/sign-in", http.StatusOK},
		{"/about", http.StatusOK},
		{"/console/log", http.StatusOK},
		{"/pricing/secret-model", http.StatusOK},
		{"/pricing/never-existed", http.StatusOK},
		{"/help/guides/never-existed", http.StatusNotFound},
		{"/never-existed", http.StatusNotFound},
		{"/wp-login.php", http.StatusNotFound},
	} {
		t.Run(tc.target, func(t *testing.T) {
			response := open(http.MethodGet, tc.target)
			assert.Equal(t, tc.status, response.Code)
			assert.Equal(t, "noindex", response.Header().Get("X-Robots-Tag"))
			assert.Contains(t, response.Body.String(), `<div id="root"`)
			assert.NotContains(t, response.Body.String(), "secret-model")
			assert.NotContains(t, response.Body.String(), "canonical")
		})
	}
}

func TestOldAddressesMoveForGoodAndKeepTheirQuery(t *testing.T) {
	open := openWebPageSite(t, "")
	for target, want := range map[string]string{
		"/terms":                  "/user-agreement",
		"/refund?aff=abc":         "/user-agreement?aff=abc",
		"/privacy/":               "/privacy-policy",
		"/status":                 "/health",
		"/docs":                   "/help",
		"/docs/api/":              "/help/api",
		"/docs/anything?x=%0D%0A": "/help?x=%0D%0A",
	} {
		response := open(http.MethodGet, target)
		assert.Equal(t, http.StatusMovedPermanently, response.Code, target)
		assert.Equal(t, want, response.Header().Get("Location"), target)
	}
}

func TestRobotsAndSitemapListOnlyPublicPagesUnderTheSiteAddress(t *testing.T) {
	open := openWebPageSite(t, "")
	robots := open(http.MethodGet, "/robots.txt")
	assert.Equal(t, http.StatusOK, robots.Code)
	assert.Contains(t, robots.Header().Get("Content-Type"), "text/plain")
	assert.Contains(t, robots.Body.String(), "Sitemap: https://site.example/sitemap.xml\n")
	assert.NotContains(t, robots.Body.String(), "Disallow")

	response := open(http.MethodGet, "/sitemap.xml")
	require.Equal(t, http.StatusOK, response.Code)
	var sitemap struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	require.NoError(t, xml.Unmarshal(response.Body.Bytes(), &sitemap))
	locations := make([]string, 0, len(sitemap.URLs))
	for _, item := range sitemap.URLs {
		locations = append(locations, item.Loc)
		page := open(http.MethodGet, strings.TrimPrefix(item.Loc, "https://site.example"))
		assert.Equal(t, http.StatusOK, page.Code, item.Loc)
		assert.Empty(t, page.Header().Get("X-Robots-Tag"), item.Loc)
	}
	assert.Contains(t, locations, "https://site.example/")
	assert.Contains(t, locations, "https://site.example/pricing/vendor%2Fopen-model")
	assert.Contains(t, locations, "https://site.example/help/guides/claude-code")
	assert.NotContains(t, response.Body.String(), "secret-model")
}

func TestClosedModelSquareIsNotOfferedToSearchEngines(t *testing.T) {
	open := openWebPageSite(t, `{"pricing":{"enabled":true,"requireAuth":true}}`)
	for _, target := range []string{"/pricing", "/pricing/vendor%2Fopen-model"} {
		response := open(http.MethodGet, target)
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "noindex", response.Header().Get("X-Robots-Tag"))
		assert.NotContains(t, response.Body.String(), "open-model")
	}
	assert.NotContains(t, open(http.MethodGet, "/sitemap.xml").Body.String(), "/pricing")
}

func TestUnreadableCatalogNeverRemovesPagesFromSearch(t *testing.T) {
	open := openWebPageSite(t, "")
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	assert.Equal(t, http.StatusServiceUnavailable, open(http.MethodGet, "/sitemap.xml").Code)
	for _, target := range []string{"/pricing", "/pricing/vendor%2Fopen-model"} {
		response := open(http.MethodGet, target)
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Empty(t, response.Header().Get("X-Robots-Tag"))
	}
}

func TestModelPriceTextShowsOnlyPricesWithOneNumber(t *testing.T) {
	quote := func(kind string, base map[string]float64) publicCatalogModel {
		return publicCatalogModel{DisplayPrice: &billingexpr.DisplayQuote{Kind: kind, Base: base, LowestRatio: 0.6}}
	}
	assert.Equal(t, "最低 ×0.6：输入 $2.4 / 百万 tokens，输出 $12 / 百万 tokens",
		modelPriceText(quote("token", map[string]float64{"input": 4, "output": 20})))
	assert.Empty(t, modelPriceText(quote("rule", nil)))
	assert.Empty(t, modelPriceText(quote("token", map[string]float64{"input": 4})))
	assert.Empty(t, modelPriceText(publicCatalogModel{}))
}

// A page added to the web application without a line in consoleSections would be
// answered with a 404 status.
func TestConsoleSectionsCoverEveryWebRoute(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/routeTree.gen.ts")
	require.NoError(t, err)
	block := firstGroup(t, `(?s)export interface FileRoutesByFullPath \{(.*?)\n\}`, string(source))
	routes := regexp.MustCompile(`'/([^/'$]+)`).FindAllStringSubmatch(block, -1)
	require.Greater(t, len(routes), 50)
	for _, route := range routes {
		assert.Contains(t, consoleSections, route[1])
	}
}
