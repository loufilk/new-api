//go:build newapi_admin_read_rehearsal

package isolation

import (
	"errors"
	"net/http"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

var errAdminReadUnmanagedLimiter = errors.New("admin-read rehearsal requires the existing Redis limiter when API rate limiting is enabled")

// adminReadRehearsalHandler is an uncalled, build-tagged HTTP boundary, not a
// serving process. Neither its constructor nor its zero value opens a listener,
// initializes a database, or registers the host router or application workers.
// Valid authenticated requests still use the host's existing global resources,
// including PAT audit writes. A separate bootstrap and resource contract are
// required before this can become an independently deployable process.
type adminReadRehearsalHandler struct {
	engine     *gin.Engine
	admission  adminReadAdmission
	registered map[string]string
}

// newAdminReadRehearsalHandler deliberately remains package-private. There is no
// main/role/environment integration and no injectable authentication callback.
// The embedded manifest owns paths; this function only binds its handler names
// to the original controller functions and the original middleware chain.
func newAdminReadRehearsalHandler(role, scope string) (*adminReadRehearsalHandler, error) {
	admission, err := newAdminReadAdmission(role, scope)
	if err != nil {
		return nil, err
	}
	// GlobalAPIRateLimit would otherwise start an unowned cleanup goroutine in
	// the in-memory limiter constructor. Do not disable that limiter or pretend
	// the isolated handler owns its lifecycle: reject this configuration.
	if common.GlobalApiRateLimitEnable && !common.RedisEnabled {
		return nil, errAdminReadUnmanagedLimiter
	}

	bindings := make(map[string]gin.HandlerFunc)
	for _, handler := range []gin.HandlerFunc{
		controller.GetAllLogs,
		controller.GetLogsStat,
		controller.ExportAllLogs,
		controller.GetAllQuotaDates,
		controller.GetQuotaDatesByUser,
		controller.GetAllFlowQuotaDates,
	} {
		function := runtime.FuncForPC(reflect.ValueOf(handler).Pointer())
		if function == nil {
			return nil, errAdminReadAdmission
		}
		name := function.Name()
		if _, duplicate := bindings[name]; duplicate {
			return nil, errAdminReadAdmission
		}
		bindings[name] = handler
	}
	if len(bindings) != len(admission.handlersByPath) {
		return nil, errAdminReadAdmission
	}
	paths := make([]string, 0, len(admission.handlersByPath))
	for path, name := range admission.handlersByPath {
		if !strings.HasPrefix(path, "/api/") || bindings[name] == nil {
			return nil, errAdminReadAdmission
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)

	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.RedirectFixedPath = false
	engine.HandleMethodNotAllowed = false
	engine.RemoveExtraSlash = false
	engine.UseRawPath = false
	if err := middleware.ConfigureTrustedProxies(engine); err != nil {
		return nil, err
	}
	// Preserve the host's root middleware order (main.go), then the exact API
	// middleware order (router/api-router.go). Do not mount SetApiRouter: it also
	// registers writes, public routes, session operations and other modules.
	engine.Use(middleware.PanicRecover(), middleware.RequestId(), middleware.Version(), middleware.I18n())
	middleware.SetUpLogger(engine)
	api := engine.Group("/api")
	api.Use(middleware.RouteTag("api"), gzip.Gzip(gzip.DefaultCompression), middleware.AccessTokenAudit(), middleware.BodyStorageCleanup(), middleware.GlobalAPIRateLimit())
	for _, path := range paths {
		api.GET(strings.TrimPrefix(path, "/api"), middleware.AdminAuth(), bindings[admission.handlersByPath[path]])
	}

	registered := make(map[string]string, len(paths))
	for _, route := range engine.Routes() {
		if !admission.permits(route.Method, route.Path, route.Handler) {
			return nil, errAdminReadAdmission
		}
		registered[route.Path] = route.Handler
	}
	if len(registered) != len(paths) {
		return nil, errAdminReadAdmission
	}
	return &adminReadRehearsalHandler{engine: engine, admission: admission, registered: registered}, nil
}

// ServeHTTP rejects at the outer boundary, before Gin can normalize or redirect
// a path, run middleware, dispatch a plugin, or serve a fallback. The handler
// identity comes from our verified registration, never a client-supplied header.
func (h *adminReadRehearsalHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if h == nil || h.engine == nil || r == nil || r.URL == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	path, _, _ := strings.Cut(r.RequestURI, "?")
	if r.URL.IsAbs() || r.URL.Host != "" || r.URL.User != nil || r.URL.Opaque != "" || r.URL.Fragment != "" || r.URL.RawFragment != "" ||
		r.URL.RawPath != "" || r.URL.Path != path || r.URL.RequestURI() != r.RequestURI ||
		!h.admission.permits(r.Method, r.RequestURI, h.registered[path]) {
		http.NotFound(w, r)
		return
	}
	h.engine.ServeHTTP(w, r)
}
