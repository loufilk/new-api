// Package canvaslink links the external canvas site to new-api accounts with
// a one-time authorization code and issues each member a dedicated API token.
package canvaslink

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/middleware"
)

const (
	ExtensionName = "canvaslink"
	ModelsName    = "canvas_link_models"
	RoutesName    = "canvas_link_routes"
)

type handler struct {
	cfg              Config
	sweepDiagnostics common.InMemoryRateLimiter
}

// Register contributes the canvas link tables and routes. It reads
// CANVAS_LINK_* once; an enabled module with invalid settings fails startup.
func Register(reg *extension.Registry) error {
	if reg == nil {
		return fmt.Errorf("canvaslink: registry must not be nil")
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	if err := reg.RegisterModelSet(extension.ModelSet{
		Extension: ExtensionName,
		Name:      ModelsName,
		Phase:     extension.PhaseAfterCoreModels,
		Models:    []any{&Code{}, &Binding{}},
	}); err != nil {
		return err
	}
	h := &handler{cfg: cfg}
	h.sweepDiagnostics.Init(0)
	return reg.RegisterRouteSet(extension.RouteSet{
		Extension: ExtensionName,
		Name:      RoutesName,
		Priority:  extension.PriorityBeforePlugin,
		RegisterScoped: func(scopes extension.RouteScopes) error {
			if scopes.BrowserSession == nil || scopes.API == nil || scopes.AnonymousRequestBodyLimit == nil {
				return fmt.Errorf("canvaslink: required host API route scopes are unavailable")
			}
			// The browser-session scope accepts only the refresh cookie with
			// the host origin guard; bearer access tokens and PATs never apply.
			browser := scopes.BrowserSession.Group("/canvas-link", h.requireEnabled)
			browser.GET("/config", h.config)
			browser.POST("/authorize", middleware.UserCriticalRateLimit("canvas-link"), h.authorize)
			// Server-to-server exchange authenticated by the shared secret header.
			server := scopes.API.Group("/canvas-link", h.requireEnabled)
			server.POST("/exchange", scopes.AnonymousRequestBodyLimit, h.exchange)
			return nil
		},
	})
}
