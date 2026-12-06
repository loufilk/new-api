package isolation

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These source contracts do not import model/controller, run their TestMain,
// open a DB, or activate the isolated admin role. They guard the cancellation
// boundary only; a later PostgreSQL fixture must verify driver cancellation.
func TestQuotaReportHTTPContextIsNotDetached(t *testing.T) {
	for _, tc := range []struct {
		handler string
		callee  string
	}{
		{"GetAllQuotaDates", "model.GetAllQuotaDatesWithContext"},
		{"GetQuotaDatesByUser", "model.GetQuotaDataGroupByUserWithContext"},
		{"GetAllFlowQuotaDates", "model.GetFlowQuotaDataWithContext"},
	} {
		t.Run(tc.handler, func(t *testing.T) {
			body := quotaReportSourceBody(t, "controller/usedata.go", tc.handler)
			calls := quotaReportSourceCalls(t, body, tc.callee)
			require.Len(t, calls, 1)
			require.NotEmpty(t, calls[0].Args)
			assert.Equal(t, "c.Request.Context()", quotaReportSourceExpr(t, calls[0].Args[0]))
		})
	}
}

func TestQuotaReportSQLAndUsernameBranchKeepCallerContext(t *testing.T) {
	for _, name := range []string{
		"GetAllQuotaDatesWithContext",
		"GetQuotaDataGroupByUserWithContext",
		"GetQuotaDataByUsernameWithContext",
	} {
		t.Run(name, func(t *testing.T) {
			body := quotaReportSourceBody(t, "model/usedata.go", name)
			calls := quotaReportSourceCalls(t, body, "DB.WithContext")
			require.Len(t, calls, 1)
			require.Len(t, calls[0].Args, 1)
			assert.Equal(t, "ctx", quotaReportSourceExpr(t, calls[0].Args[0]))
			assert.Empty(t, quotaReportSourceCalls(t, body, "DB.Table"), "no detached report SQL")
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.Background"), "no replacement context")
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.WithoutCancel"), "no discarded cancellation")
		})
	}
	body := quotaReportSourceBody(t, "model/usedata.go", "GetAllQuotaDatesWithContext")
	calls := quotaReportSourceCalls(t, body, "GetQuotaDataByUsernameWithContext")
	require.Len(t, calls, 1)
	require.Len(t, calls[0].Args, 4)
	assert.Equal(t, "ctx", quotaReportSourceExpr(t, calls[0].Args[0]))
	assert.Empty(t, quotaReportSourceCalls(t, body, "GetQuotaDataByUsername"), "filtered branch cannot reenter the detached wrapper")
}

func TestQuotaReportLegacyAPIsRemainBackgroundWrappers(t *testing.T) {
	for _, tc := range []struct {
		name string
		call string
	}{
		{"GetAllQuotaDates", "GetAllQuotaDatesWithContext(context.Background(), startTime, endTime, username)"},
		{"GetQuotaDataGroupByUser", "GetQuotaDataGroupByUserWithContext(context.Background(), startTime, endTime)"},
		{"GetQuotaDataByUsername", "GetQuotaDataByUsernameWithContext(context.Background(), username, startTime, endTime)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := quotaReportSourceBody(t, "model/usedata.go", tc.name)
			require.Len(t, body.List, 1)
			result, ok := body.List[0].(*ast.ReturnStmt)
			require.True(t, ok)
			require.Len(t, result.Results, 1)
			assert.Equal(t, tc.call, quotaReportSourceExpr(t, result.Results[0]))
		})
	}
}

func TestFlowQuotaReportAllQueryPathsKeepCallerContext(t *testing.T) {
	const path = "model/usedata_flow.go"
	for _, tc := range []struct {
		caller string
		callee string
	}{
		{"GetFlowQuotaDataWithContext", "getRootFlowQuotaData"},
		{"GetFlowQuotaDataWithContext", "getAdminFlowQuotaData"},
		{"GetFlowQuotaDataWithContext", "getSelfFlowQuotaData"},
		{"getRootFlowQuotaData", "flowQuotaBaseQuery"},
		{"getRootFlowQuotaData", "fillFlowTokenNames"},
		{"getRootFlowQuotaData", "fillFlowChannelNames"},
		{"getAdminFlowQuotaData", "flowQuotaBaseQuery"},
		{"getAdminFlowQuotaData", "fillFlowChannelNames"},
		{"getSelfFlowQuotaData", "flowQuotaBaseQuery"},
		{"getSelfFlowQuotaData", "fillFlowTokenNames"},
		{"flowQuotaBaseQuery", "DB.WithContext"},
		{"fillFlowTokenNames", "DB.WithContext"},
		{"fillFlowChannelNames", "DB.WithContext"},
	} {
		t.Run(tc.caller+"/"+tc.callee, func(t *testing.T) {
			body := quotaReportSourceBody(t, path, tc.caller)
			calls := quotaReportSourceCalls(t, body, tc.callee)
			require.Len(t, calls, 1)
			require.NotEmpty(t, calls[0].Args)
			assert.Equal(t, "ctx", quotaReportSourceExpr(t, calls[0].Args[0]))
			assert.Empty(t, quotaReportSourceCalls(t, body, "DB.Table"), "no detached table query")
			assert.Empty(t, quotaReportSourceCalls(t, body, "DB.Model"), "no detached model query")
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.Background"), "no replacement context")
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.WithoutCancel"), "no discarded cancellation")
		})
	}

	legacy := quotaReportSourceBody(t, path, "GetFlowQuotaData")
	calls := quotaReportSourceCalls(t, legacy, "GetFlowQuotaDataWithContext")
	require.Len(t, calls, 1)
	require.NotEmpty(t, calls[0].Args)
	assert.Equal(t, "context.Background()", quotaReportSourceExpr(t, calls[0].Args[0]))
	self := quotaReportSourceBody(t, "controller/usedata.go", "GetUserFlowQuotaDates")
	assert.Len(t, quotaReportSourceCalls(t, self, "model.GetFlowQuotaData"), 1, "self endpoint remains on the legacy path")
}

func TestFlowQuotaReportDiscardsRowsOnCancellationAfterLookup(t *testing.T) {
	body := quotaReportSourceBody(t, "model/usedata_flow.go", "GetFlowQuotaDataWithContext")
	require.GreaterOrEqual(t, len(body.List), 3)
	last := len(body.List) - 1
	_, ok := body.List[last].(*ast.ReturnStmt)
	require.True(t, ok)
	guard, ok := body.List[last-1].(*ast.IfStmt)
	require.True(t, ok, "check for cancellation before returning report results")
	_, ok = body.List[last-2].(*ast.SwitchStmt)
	require.True(t, ok, "cancellation check follows the report and enrichment")
	init, ok := guard.Init.(*ast.AssignStmt)
	require.True(t, ok)
	require.Len(t, init.Lhs, 1)
	require.Len(t, init.Rhs, 1)
	errName := quotaReportSourceExpr(t, init.Lhs[0])
	assert.Equal(t, "ctx.Err()", quotaReportSourceExpr(t, init.Rhs[0]))
	assert.Equal(t, errName+" != nil", quotaReportSourceExpr(t, guard.Cond))
	require.Len(t, guard.Body.List, 1)
	result, ok := guard.Body.List[0].(*ast.ReturnStmt)
	require.True(t, ok)
	require.Len(t, result.Results, 2)
	assert.Equal(t, "nil", quotaReportSourceExpr(t, result.Results[0]))
	assert.Equal(t, errName, quotaReportSourceExpr(t, result.Results[1]))
}

func quotaReportSourceBody(t *testing.T, path, name string) *ast.BlockStmt {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", "..", path), nil, 0)
	require.NoError(t, err)
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			require.NotNil(t, fn.Body)
			return fn.Body
		}
	}
	t.Fatalf("missing source function %s in %s", name, path)
	return nil
}

func quotaReportSourceCalls(t *testing.T, body *ast.BlockStmt, name string) []*ast.CallExpr {
	t.Helper()
	var calls []*ast.CallExpr
	ast.Inspect(body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok && quotaReportSourceExpr(t, call.Fun) == name {
			calls = append(calls, call)
		}
		return true
	})
	return calls
}

func quotaReportSourceExpr(t *testing.T, expr ast.Expr) string {
	t.Helper()
	var output bytes.Buffer
	require.NoError(t, format.Node(&output, token.NewFileSet(), expr))
	return output.String()
}
