package main

import (
	"errors"
	"net/http"
	"reflect"
	"runtime"
	"strings"

	"github.com/QuantumNous/new-api/controller"
	"github.com/gin-gonic/gin"
)

type adminReadIngressRoute struct{ method, path string }

// Probe methods and the aggregate are the entire allowlist. Snapshot the
// actual host registrations before bind; no new routes or auth chain.
func newAdminReadIngress(engine *gin.Engine) (http.Handler, error) {
	const mismatch = adminReadIngressEnv + ": required host registration missing or changed"
	if engine == nil {
		return nil, errors.New(mismatch)
	}
	expected := map[adminReadIngressRoute]gin.HandlerFunc{
		{http.MethodGet, "/api/log/stat"}: controller.GetLogsStat,
		{http.MethodGet, "/api/healthz"}:  controller.GetHealthz,
		{http.MethodHead, "/api/healthz"}: controller.GetHealthz,
		{http.MethodGet, "/api/readyz"}:   controller.GetReadyz,
		{http.MethodHead, "/api/readyz"}:  controller.GetReadyz,
	}
	allowed := make(map[adminReadIngressRoute]struct{}, len(expected))
	for _, route := range engine.Routes() {
		key := adminReadIngressRoute{route.Method, route.Path}
		if handler, ok := expected[key]; ok {
			if route.Handler != runtime.FuncForPC(reflect.ValueOf(handler).Pointer()).Name() {
				return nil, errors.New(mismatch)
			}
			allowed[key] = struct{}{}
		}
	}
	if len(allowed) != len(expected) {
		return nil, errors.New(mismatch)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apply the policy before Gin's path correction, global CORS, or its
		// NoRoute plugin dispatcher. Query parameters are not reparsed or rewritten.
		if r.URL != nil && r.URL.Scheme == "" && r.URL.Host == "" && r.URL.Opaque == "" &&
			r.URL.User == nil && r.URL.Fragment == "" && r.URL.RawFragment == "" && len(r.Header.Values("Upgrade")) == 0 {
			path, query, hasQuery := strings.Cut(r.RequestURI, "?")
			_, permitted := allowed[adminReadIngressRoute{r.Method, path}]
			if permitted && path == r.URL.Path && path == r.URL.EscapedPath() && r.URL.RawPath == "" &&
				query == r.URL.RawQuery && hasQuery == (r.URL.ForceQuery || r.URL.RawQuery != "") {
				engine.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		http.NotFound(w, r)
	}), nil
}
