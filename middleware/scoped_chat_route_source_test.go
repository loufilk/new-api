package middleware

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// Source pin, not a runtime authentication/Redis/router acceptance result.
// It catches attaching the guard after httpRouter's inherited Distribute.
func TestScopedChatSourceKeepsNativeRegistrationBeforeDistribute(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../router/relay-router.go", nil, 0)
	require.NoError(t, err)
	var setup *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "SetRelayRouter" {
			setup = fn
		}
	}
	require.NotNil(t, setup)
	uses := map[string]token.Pos{}
	var native []*ast.CallExpr
	parentIsV1 := false
	ast.Inspect(setup.Body, func(node ast.Node) bool {
		if assign, ok := node.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 {
			if name, ok := assign.Lhs[0].(*ast.Ident); ok && name.Name == "relayV1Router" {
				call, ok := assign.Rhs[0].(*ast.CallExpr)
				parentIsV1 = ok && scopedRouteCall(call, "router", "Group") && len(call.Args) == 1 && scopedRouteLiteral(call.Args[0]) == "/v1"
			}
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if !ok {
			return true
		}
		if receiver.Name == "relayV1Router" && selector.Sel.Name == "Use" {
			for _, arg := range call.Args {
				if use, ok := arg.(*ast.CallExpr); ok {
					if fn, ok := use.Fun.(*ast.SelectorExpr); ok {
						uses[fn.Sel.Name] = use.Pos()
					}
				}
			}
		}
		if (receiver.Name == "httpRouter" || receiver.Name == "relayV1Router") && selector.Sel.Name == "POST" && len(call.Args) > 0 && scopedRouteLiteral(call.Args[0]) == "/chat/completions" {
			native = append(native, call)
		}
		return true
	})
	require.True(t, parentIsV1)
	require.Len(t, native, 1)
	registration := native[0]
	require.True(t, scopedRouteCall(registration, "relayV1Router", "POST"))
	require.Len(t, registration.Args, 4)
	guard, ok := registration.Args[1].(*ast.CallExpr)
	require.True(t, ok)
	require.True(t, scopedRouteCall(guard, "middleware", "ScopedChatReservationIngress"))
	require.Empty(t, guard.Args)
	distribute, ok := registration.Args[2].(*ast.CallExpr)
	require.True(t, ok)
	require.True(t, scopedRouteCall(distribute, "middleware", "Distribute"))
	require.Empty(t, distribute.Args)
	terminal, ok := registration.Args[3].(*ast.FuncLit)
	require.True(t, ok)
	require.Len(t, terminal.Body.List, 1)
	statement, ok := terminal.Body.List[0].(*ast.ExprStmt)
	require.True(t, ok)
	relay, ok := statement.X.(*ast.CallExpr)
	require.True(t, ok)
	require.True(t, scopedRouteCall(relay, "controller", "Relay"))
	require.Len(t, relay.Args, 2)
	format, ok := relay.Args[1].(*ast.SelectorExpr)
	require.True(t, ok)
	pkg, ok := format.X.(*ast.Ident)
	require.True(t, ok)
	require.Equal(t, "types", pkg.Name)
	require.Equal(t, "RelayFormatOpenAI", format.Sel.Name)
	previous := token.NoPos
	for _, name := range []string{"RouteTag", "SystemPerformanceCheck", "TokenAuth", "ModelRequestRateLimit"} {
		position, found := uses[name]
		require.True(t, found, name)
		require.Greater(t, position, previous, name)
		require.Less(t, position, registration.Pos(), name)
		previous = position
	}
}

func TestScopedChatSourceProductionWrapperCannotArm(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "scoped_chat_reservation.go", nil, 0)
	require.NoError(t, err)
	var wrapper *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "ScopedChatReservationIngress" {
			wrapper = fn
		}
	}
	require.NotNil(t, wrapper)
	require.Len(t, wrapper.Body.List, 1)
	ret, ok := wrapper.Body.List[0].(*ast.ReturnStmt)
	require.True(t, ok)
	require.Len(t, ret.Results, 1)
	call, ok := ret.Results[0].(*ast.CallExpr)
	require.True(t, ok)
	name, ok := call.Fun.(*ast.Ident)
	require.True(t, ok)
	require.Equal(t, "scopedChatReservationIngress", name.Name)
	require.Len(t, call.Args, 1)
	arm, ok := call.Args[0].(*ast.Ident)
	require.True(t, ok)
	require.Equal(t, "false", arm.Name)
}

func scopedRouteCall(call *ast.CallExpr, receiver, name string) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == receiver && selector.Sel.Name == name
}
func scopedRouteLiteral(expr ast.Expr) string {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(literal.Value)
	if err != nil {
		return ""
	}
	return s
}
