// Package canvaslink links the external canvas site to new-api accounts with
// a one-time authorization code and issues each member a dedicated API token.
package canvaslink

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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
	if err := reg.RegisterRouteSet(extension.RouteSet{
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
			// Do not let a mixed rollout silently accept an unguarded write in
			// either direction. Older servers do not have the new endpoints.
			admin.PUT("", middleware.CriticalRateLimit(), rejectUnversionedWrite)
			admin.POST("/rotate-secret", middleware.CriticalRateLimit(), rejectUnversionedWrite)
			admin.PUT("/edit", middleware.CriticalRateLimit(), h.putConfig)
			admin.POST("/edit/rotate-secret", middleware.CriticalRateLimit(), h.rotateSecret)
			// Server-to-server exchange authenticated by the shared secret header.
			server := scopes.API.Group("/canvas-link", h.requireEnabled)
			server.POST("/exchange", scopes.AnonymousRequestBodyLimit, h.exchange)
			return nil
		},
	}); err != nil {
		return err
	}
	middleware.SetCanvasGroupResolver(h.relayGroups)
	return nil
}

// canvasGroupProofLabel versions the proof Canvas Studio sends with member
// requests: base64url (no padding) of HMAC-SHA256 keyed with SHA-256(secret)
// over the label and the token key without "sk-". A leaked proof works only
// with its own key and cannot be used at the exchange endpoint. The HMAC key is
// the stored digest, so anyone who can read CanvasLinkConfigSecret can forge a
// proof for a key of their own; that trade-off is accepted and documented.
const canvasGroupProofLabel = "canvas-only-groups/v1:"

func canvasGroupProof(secretDigest [sha256.Size]byte, tokenKey string) []byte {
	mac := hmac.New(sha256.New, secretDigest[:])
	mac.Write([]byte(canvasGroupProofLabel + tokenKey))
	return mac.Sum(nil)
}

func (h *handler) relayGroups(proof, tokenKey, userGroup string) []string {
	provided, err := base64.RawURLEncoding.Strict().DecodeString(proof)
	if err != nil || len(provided) != sha256.Size || tokenKey == "" {
		return nil
	}
	cfg, _, err := h.runtimeConfig()
	if err != nil || !cfg.Enabled || !cfg.groupAllowed(userGroup) {
		return nil
	}
	matched := 0
	for _, digest := range cfg.secretDigests {
		matched |= subtle.ConstantTimeCompare(provided, canvasGroupProof(digest, tokenKey))
	}
	if matched != 1 {
		return nil
	}
	return cfg.CanvasGroups
}
