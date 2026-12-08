package router

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// SetProcessRouter mounts the core standalone contract. The combined entry
// point remains SetRouter. No unrecognized role can inherit a fallback router.
func SetProcessRouter(engine *gin.Engine, assets WebAssets, role extension.ProcessRole) error {
	return setProcessRouterWithRegistry(engine, assets, role, extension.Default())
}

func setProcessRouterWithRegistry(engine *gin.Engine, assets WebAssets, role extension.ProcessRole, registry *extension.Registry) error {
	if engine == nil || registry == nil || !role.Valid() {
		return errors.New("router: invalid standalone process composition")
	}
	// This is the reviewed core build manifest, including schema-only modules.
	if err := registry.ValidateStandaloneManifest([]string{"imagegen", "chuanapi", "canvaslink"}); err != nil {
		return err
	}
	if role == extension.ProcessWorker {
		setProbeRoutes(engine)
		engine.NoRoute(controller.RelayNotFound)
		return nil
	}
	engine.Use(middleware.CORS())
	if role == extension.ProcessAdmin {
		// This precedes authentication and every handler that could dispatch.
		// Reads and durable system-task submissions keep their original chains.
		engine.Use(standaloneAdminDispatchGuard)
		scopes := SetApiRouter(engine)
		for _, priority := range extension.RoutePriorities() {
			if err := registry.ApplyRoutesForProcess(scopes, priority, role); err != nil {
				return err
			}
		}
		setFrontendRouter(engine, assets, func(c *gin.Context) { c.Next() })
		return nil
	}

	// Native plugin routes under /api are available by their /<plugin>/ alias.
	// A removed control endpoint must not become a paid plugin fallback.
	engine.Use(func(c *gin.Context) {
		path := c.Request.URL.Path
		probe := path == "/api/healthz" || path == "/api/readyz"
		if !probe && (path == "/api" || strings.HasPrefix(path, "/api/") || path == "/public-api" || strings.HasPrefix(path, "/public-api/")) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	})
	setProbeRoutes(engine)
	SetDashboardRouter(engine)
	SetRelayRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	SetVideoRouter(engine)
	SetTaskRouter(engine)
	scopes := extension.RouteScopes{Engine: engine}
	if err := registry.ApplyRoutesForProcess(scopes, extension.PriorityBeforePlugin, role); err != nil {
		return err
	}
	dispatch := SetPluginRouter(engine)
	if err := registry.ApplyRoutesForProcess(scopes, extension.PriorityAfterPlugin, role); err != nil {
		return err
	}
	engine.NoRoute(dispatch, controller.RelayNotFound)
	return nil
}

func setProbeRoutes(engine *gin.Engine) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		engine.Handle(method, "/api/healthz", middleware.DisableCache(), controller.GetHealthz)
		engine.Handle(method, "/api/readyz", middleware.DisableCache(), controller.GetReadyz)
	}
}

func standaloneAdminDispatchGuard(c *gin.Context) {
	blocked := false
	switch c.Request.Method + " " + c.FullPath() {
	case "POST /api/user/key-diagnostics/runs", "POST /api/user/playground/chat",
		"GET /api/channel/test/:id", "POST /api/plugin/task/:key/dryrun", "POST /api/request_plugin/dry_run":
		blocked = true
	}
	if blocked {
		c.Header("Cache-Control", "no-store")
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "standalone_dispatch_unavailable"})
		return
	}
	c.Next()
}
