// Package canvaslink links the external canvas site to new-api accounts with
// a one-time authorization code and issues each member a dedicated API token.
package canvaslink

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
)

const (
	ExtensionName = "canvaslink"
	ModelsName    = "canvas_link_models"
	RoutesName    = "canvas_link_routes"
)

type handler struct {
	cfg              Config
	envErr           error
	cacheMu          sync.Mutex
	writeMu          sync.Mutex
	cached           bool
	cachedRaw        string
	cachedConfig     Config
	cachedErr        error
	nextSweep        atomic.Int64
	sweepDiagnostics common.InMemoryRateLimiter
}

// Register contributes schema and admin-owned routes. Runtime config uses the
// shared host option snapshot; legacy environment values are the fallback.
func Register(reg *extension.Registry) error {
	if reg == nil {
		return fmt.Errorf("canvaslink: registry must not be nil")
	}
	cfg, envErr := LoadConfig()
	if err := reg.RegisterModelSet(extension.ModelSet{
		Extension: ExtensionName,
		Name:      ModelsName,
		Phase:     extension.PhaseAfterCoreModels,
		Models:    []any{&Code{}, &Binding{}, &TextBinding{}},
	}); err != nil {
		return err
	}
	h := &handler{cfg: cfg, envErr: envErr}
	h.sweepDiagnostics.Init(0)
	if err := reg.RegisterLifecycleSet(extension.LifecycleSet{
		Extension: ExtensionName, Name: "canvas_link_schema", Phase: extension.PhaseBeforeBackgroundWorkers,
		Owner: extension.ProcessAdmin, Run: func() error { return CheckSchema(context.Background(), model.DB) },
	}); err != nil {
		return err
	}
	return reg.RegisterRouteSet(extension.RouteSet{
		Extension: ExtensionName,
		Name:      RoutesName,
		Priority:  extension.PriorityBeforePlugin,
		Owner:     extension.ProcessAdmin,
		RegisterScoped: func(scopes extension.RouteScopes) error {
			if scopes.BrowserSession == nil || scopes.API == nil || scopes.AnonymousRequestBodyLimit == nil || scopes.RootOptions == nil {
				return fmt.Errorf("canvaslink: required host API route scopes are unavailable")
			}
			// The browser-session scope accepts only the refresh cookie with
			// the host origin guard; bearer access tokens and PATs never apply.
			browser := scopes.BrowserSession.Group("/canvas-link", h.requireEnabled)
			browser.GET("/config", h.config)
			browser.POST("/authorize", middleware.UserCriticalRateLimit("canvas-link"), h.authorize)
			admin := scopes.RootOptions.Group("/canvas-link", middleware.DisableCache(), middleware.SessionCookieOriginGuard())
			admin.GET("", h.getConfig)
			admin.PUT("", middleware.CriticalRateLimit(), h.putConfig)
			admin.POST("/rotate-secret", middleware.CriticalRateLimit(), h.rotateSecret)
			// Server-to-server exchange authenticated by the shared secret header.
			server := scopes.API.Group("/canvas-link", h.requireEnabled)
			server.POST("/exchange", scopes.AnonymousRequestBodyLimit, h.exchange)
			return nil
		},
	})
}
