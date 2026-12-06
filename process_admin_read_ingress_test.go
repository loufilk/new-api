package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/QuantumNous/new-api/router"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminReadIngressLaunchPolicy(t *testing.T) {
	const enabled = "isolated-aggregate"
	valid := adminReadIngressLaunch{role: "combined", nodeType: "slave", bindAddress: "127.0.0.1", managedServe: true}
	for _, raw := range []string{"", "off"} {
		on, err := parseAdminReadIngress(raw, adminReadIngressLaunch{})
		require.NoError(t, err)
		require.False(t, on)
	}
	on, err := parseAdminReadIngress(enabled, valid)
	require.NoError(t, err)
	require.True(t, on)
	on, err = parseAdminReadIngress("unknown-sensitive-placeholder", valid)
	require.False(t, on)
	require.ErrorContains(t, err, adminReadIngressEnv)
	require.NotContains(t, err.Error(), "unknown-sensitive-placeholder")
	for _, tc := range []struct {
		name  string
		alter func(*adminReadIngressLaunch)
	}{
		{"implicit combined", func(v *adminReadIngressLaunch) { v.role = "" }},
		{"standalone admin", func(v *adminReadIngressLaunch) { v.role = "admin" }},
		{"standalone gateway", func(v *adminReadIngressLaunch) { v.role = "gateway" }},
		{"standalone worker", func(v *adminReadIngressLaunch) { v.role = "worker" }},
		{"master", func(v *adminReadIngressLaunch) { v.nodeType = "master" }},
		{"unmanaged or migrator", func(v *adminReadIngressLaunch) { v.managedServe = false }},
		{"wildcard", func(v *adminReadIngressLaunch) { v.bindAddress = "0.0.0.0" }},
		{"hostname", func(v *adminReadIngressLaunch) { v.bindAddress = "localhost" }},
		{"fallback only", func(v *adminReadIngressLaunch) { v.bindAddress = ""; v.fallbackHost = "127.0.0.1" }},
		{"conflicting host", func(v *adminReadIngressLaunch) { v.fallbackHost = "0.0.0.0" }},
		{"desktop", func(v *adminReadIngressLaunch) { v.hasDesktopProof = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := valid
			tc.alter(&invalid)
			on, err := parseAdminReadIngress(enabled, invalid)
			require.False(t, on)
			require.ErrorContains(t, err, adminReadIngressEnv)
		})
	}
}

func TestAdminReadIngressRetainsOriginalAuthAndDeniesOtherIngress(t *testing.T) {
	engine := gin.New()
	seenURI := ""
	engine.Use(func(c *gin.Context) { seenURI = c.Request.RequestURI })
	engine.NoRoute(func(c *gin.Context) { c.Status(http.StatusTeapot) })
	router.SetApiRouter(engine)
	previousLimit := common.GlobalApiRateLimitEnable
	common.GlobalApiRateLimitEnable = false // offline; do not initiate Redis work
	t.Cleanup(func() { common.GlobalApiRateLimitEnable = previousLimit })
	ingress, err := newAdminReadIngress(engine)
	require.NoError(t, err)
	gate := lifecycle.NewGate()
	wrapped := gate.Wrap(ingress)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		out := httptest.NewRecorder()
		wrapped.ServeHTTP(out, httptest.NewRequest(method, "/api/healthz", nil))
		require.Equal(t, http.StatusOK, out.Code)
		require.Equal(t, "/api/healthz", seenURI)
	}
	const stat = "/api/log/stat?username=a%2Fb&request_id=x&request_id=y"
	out := httptest.NewRecorder()
	wrapped.ServeHTTP(out, httptest.NewRequest(http.MethodGet, stat, nil))
	require.Equal(t, stat, seenURI, "do not rewrite or filter request query")
	require.Equal(t, http.StatusUnauthorized, out.Code, "same AdminAuth must reject guests")
	require.Contains(t, out.Body.String(), "AUTH_UNAUTHORIZED")

	for _, tc := range []struct{ method, target string }{
		{http.MethodHead, "/api/log/stat"},
		{http.MethodPost, "/api/log/stat"},
		{http.MethodOptions, "*"},
		{http.MethodGet, "/api/log/stat/"},
		{http.MethodGet, "/api/log/%73tat"},
		{http.MethodGet, "/api/log%2Fstat"},
		{http.MethodGet, "/api//log/stat"},
		{http.MethodGet, "/api/log/./stat"},
		{http.MethodGet, "/api/log/../log/stat"},
		{http.MethodGet, "/API/log/stat"},
		{http.MethodGet, "http://example.invalid/api/log/stat"},
		{http.MethodGet, "/api/log/"},
		{http.MethodGet, "/api/log/export"},
		{http.MethodGet, "/api/data/"},
		{http.MethodGet, "/api/data/users"},
		{http.MethodGet, "/api/data/flow"},
		{http.MethodGet, "/api/oauth/example"},
		{http.MethodPost, "/api/user/auth/refresh"},
		{http.MethodPost, "/api/user/usdt/notify"},
		{http.MethodGet, "/api/user/epay/notify"},
		{http.MethodGet, "/v1/responses"},
		{http.MethodPost, "/pg/chat/completions"},
		{http.MethodGet, "/fixture-plugin-any"},
	} {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			seenURI = ""
			denied := httptest.NewRecorder()
			wrapped.ServeHTTP(denied, httptest.NewRequest(tc.method, tc.target, nil))
			require.Equal(t, http.StatusNotFound, denied.Code)
			require.Equal(t, "private, no-store", denied.Header().Get("Cache-Control"))
			require.Empty(t, seenURI, "nonallowlisted ingress must not reach Gin")
		})
	}
	// A mismatch between the request target and net/http's parsed URL must not
	// cause the allowlist to authorize whatever path a later layer will use.
	mismatched := httptest.NewRequest(http.MethodGet, "/api/log/stat", nil)
	mismatched.URL.Path = "/api/log/export"
	out = httptest.NewRecorder()
	wrapped.ServeHTTP(out, mismatched)
	require.Equal(t, http.StatusNotFound, out.Code)
	require.Empty(t, seenURI)
	upgrade := httptest.NewRequest(http.MethodGet, "/api/log/stat", nil)
	upgrade.Header.Set("Connection", "Upgrade")
	upgrade.Header.Set("Upgrade", "websocket")
	out = httptest.NewRecorder()
	wrapped.ServeHTTP(out, upgrade)
	require.Equal(t, http.StatusNotFound, out.Code)
	require.Empty(t, seenURI)

	gate.BeginDrain()
	for _, path := range []string{"/api/healthz", "/api/readyz", "/api/log/stat"} {
		out = httptest.NewRecorder()
		wrapped.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusServiceUnavailable, out.Code)
		require.Empty(t, seenURI, "during drain the process gate runs before ingress")
	}
	require.NoError(t, gate.Wait(context.Background()))
}

func TestAdminReadIngressRefusesMissingOrSubstitutedHostRoute(t *testing.T) {
	ingress, err := newAdminReadIngress(gin.New())
	require.Nil(t, ingress)
	require.ErrorContains(t, err, adminReadIngressEnv)

	register := func(stat gin.HandlerFunc) *gin.Engine {
		engine := gin.New()
		engine.GET("/api/healthz", controller.GetHealthz)
		engine.HEAD("/api/healthz", controller.GetHealthz)
		engine.GET("/api/readyz", controller.GetReadyz)
		engine.HEAD("/api/readyz", controller.GetReadyz)
		engine.GET("/api/log/stat", stat)
		return engine
	}
	ingress, err = newAdminReadIngress(register(controller.GetLogsStat))
	require.NoError(t, err, "all fixture method/path registrations must match before replacing one handler")
	require.NotNil(t, ingress)
	ingress, err = newAdminReadIngress(register(func(c *gin.Context) { c.Status(http.StatusNoContent) }))
	require.Nil(t, ingress)
	require.ErrorContains(t, err, "required host registration missing or changed")
}

func TestAdminReadIngressHTTPServerOptionsAsteriskSendsToPilotGate(t *testing.T) {
	// The no-listener handler fixture above does not pass through net/http's
	// general OPTIONS handler. Keep this wiring assertion on the actual
	// application server in addition to that fixture's rejection assertion.
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	require.NoError(t, err)
	startupServers := 0
	for _, declaration := range file.Decls {
		startup, ok := declaration.(*ast.FuncDecl)
		if !ok || startup.Name.Name != "runApplication" {
			continue
		}
		ast.Inspect(startup.Body, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typ, ok := literal.Type.(*ast.SelectorExpr)
			if !ok || typ.Sel.Name != "Server" {
				return true
			}
			pkg, ok := typ.X.(*ast.Ident)
			if !ok || pkg.Name != "http" {
				return true
			}
			startupServers++
			for _, entry := range literal.Elts {
				field, ok := entry.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := field.Key.(*ast.Ident)
				if ok && key.Name == "DisableGeneralOptionsHandler" {
					value, ok := field.Value.(*ast.Ident)
					require.True(t, ok && value.Name == "adminReadIngress", "only the enabled pilot disables net/http's OPTIONS * fast path")
					return false
				}
			}
			t.Fatal("application HTTP server must delegate OPTIONS * to the enabled ingress policy")
			return false
		})
	}
	require.Equal(t, 1, startupServers, "verify actual application server wiring")
}
