package console

import (
	"fmt"

	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/modules/chuanapi/console/accountpool"
	"github.com/gin-gonic/gin"
)

const (
	ExtensionName    = "chuanapi"
	RoutesName       = "llms_routes"
	PublicRoutesName = "console_public_routes"
)

// Register contributes ChuanAPI-owned public console routes. The module owns
// both handler implementation and route wiring, so the composition root never
// imports the host controller package.
func Register(reg *extension.Registry) error {
	if reg == nil {
		return fmt.Errorf("chuanapi console: registry must not be nil")
	}
	if err := reg.RegisterRouteSet(extension.RouteSet{
		Extension: ExtensionName,
		Name:      RoutesName,
		Priority:  extension.PriorityBeforePlugin,
		Owner:     extension.ProcessAdmin,
		Register:  registerLlmsRoutes,
	}); err != nil {
		return err
	}
	return reg.RegisterRouteSet(extension.RouteSet{
		Extension:      ExtensionName,
		Name:           PublicRoutesName,
		Priority:       extension.PriorityBeforePlugin,
		Owner:          extension.ProcessAdmin,
		RegisterScoped: registerPublicRoutes,
	})
}

func registerLlmsRoutes(engine *gin.Engine) error {
	engine.GET("/llms.txt", GetLlmsIndex)
	engine.HEAD("/llms.txt", GetLlmsIndex)
	engine.GET("/llms-full.txt", GetLlmsFull)
	engine.HEAD("/llms-full.txt", GetLlmsFull)
	engine.GET("/robots.txt", GetRobots)
	engine.HEAD("/robots.txt", GetRobots)
	engine.GET("/sitemap.xml", GetSitemap)
	engine.HEAD("/sitemap.xml", GetSitemap)
	return nil
}

// registerPublicRoutes attaches console-owned public endpoints to host-built
// route scopes so middleware ordering (cache protection, route tag, rate
// limiting, session cookie origin guard, session auth) stays host-owned and is
// never reconstructed inside the module.
func registerPublicRoutes(scopes extension.RouteScopes) error {
	if scopes.API == nil || scopes.PublicAPI == nil || scopes.BrowserSession == nil || scopes.RootOptions == nil || scopes.UserSelf == nil {
		return fmt.Errorf("chuanapi console: required host API route scopes are unavailable")
	}
	if scopes.UserUsableGroups == nil || scopes.UserGroupRatio == nil {
		return fmt.Errorf("chuanapi console: required host group policy is unavailable")
	}
	scopes.BrowserSession.GET("/session", GetAuthSession)
	scopes.API.GET("/chuanapi/public-config", GetPublicConfig)
	scopes.API.HEAD("/chuanapi/public-config", GetPublicConfig)
	scopes.PublicAPI.GET("/status", GetPublicConfig)
	scopes.PublicAPI.HEAD("/status", GetPublicConfig)
	scopes.PublicAPI.GET("/pricing", GetPublicPricing)
	scopes.PublicAPI.HEAD("/pricing", GetPublicPricing)
	scopes.PublicAPI.GET("/model-lines", GetPublicModelLines)
	scopes.PublicAPI.HEAD("/model-lines", GetPublicModelLines)
	scopes.UserSelf.GET("/public-model-line", func(c *gin.Context) {
		resolvePublicModelLine(c, scopes.UserUsableGroups)
	})
	accountpool.New(scopes.UserUsableGroups, scopes.UserGroupRatio).Register(scopes.UserSelf, scopes.RootOptions)
	return nil
}
