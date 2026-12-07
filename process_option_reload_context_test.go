package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Composition-root wiring matters: using the compatibility wrapper here would
// silently lose cancellation even if the model's context-aware read is correct.
func TestOptionReloadLifecycleUsesCallerContext(t *testing.T) {
	for _, tc := range []struct {
		file, receiver, method string
		argCount               int
		callback               string
	}{
		{"main.go", "service", "RegisterSyncTopic", 2, "LoadOptionsFromDatabaseContext"},
		{"model/runtime_workers.go", "lifecycle", "Periodic", 5, "loadOptionsFromDatabaseContext"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), tc.file, nil, 0)
			require.NoError(t, err)
			found := 0
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) != tc.argCount {
					return true
				}
				method, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || method.Sel.Name != tc.method {
					return true
				}
				receiver, ok := method.X.(*ast.Ident)
				if !ok || receiver.Name != tc.receiver {
					return true
				}
				if tc.method == "RegisterSyncTopic" {
					topic, ok := call.Args[0].(*ast.SelectorExpr)
					if !ok || topic.Sel.Name != "SyncTopicOptions" {
						return true
					}
					callback, ok := call.Args[1].(*ast.SelectorExpr)
					if assert.True(t, ok, "options topic must pass the context-aware loader directly") {
						assert.Equal(t, tc.callback, callback.Sel.Name)
					}
					found++
				} else if callback, ok := call.Args[4].(*ast.Ident); ok && callback.Name == tc.callback {
					work, ok := call.Args[1].(*ast.Ident)
					if assert.True(t, ok) {
						assert.Equal(t, "work", work.Name, "quiesce must not cancel an already-running work callback")
					}
					found++
				}
				return true
			})
			assert.Equal(t, 1, found, "exactly one lifecycle-owned option reload must forward its work context")
		})
	}
}
