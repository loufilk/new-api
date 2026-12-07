package isolation

import (
	"go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These are source-boundary fixtures, not a PostgreSQL cancellation test. They
// parse the application without importing it or invoking its DB-backed TestMain.
// Driver cancellation and response behavior still require isolated acceptance.
func TestAdminLogReadsKeepRequestContextAndOriginalAuth(t *testing.T) {
	routes := quotaReportSourceBody(t, "router/api-router.go", "SetApiRouter")
	for _, tc := range []struct {
		handler string
		callee  string
		route   string
	}{
		{"GetAllLogs", "model.GetAllLogsWithContext", `"/"`},
		{"GetLogsStat", "model.SumUsedQuotaWithContext", `"/stat"`},
	} {
		t.Run(tc.handler, func(t *testing.T) {
			body := quotaReportSourceBody(t, "controller/log.go", tc.handler)
			calls := quotaReportSourceCalls(t, body, tc.callee)
			require.Len(t, calls, 1)
			require.NotEmpty(t, calls[0].Args)
			assert.Equal(t, "c.Request.Context()", quotaReportSourceExpr(t, calls[0].Args[0]))
			filters := quotaReportSourceCalls(t, body, "logFilterFromQuery")
			require.Len(t, filters, 1)
			require.Len(t, filters[0].Args, 2)
			assert.Equal(t, "true", quotaReportSourceExpr(t, filters[0].Args[1]))

			registrations := 0
			for _, route := range quotaReportSourceCalls(t, routes, "logRoute.GET") {
				if len(route.Args) == 0 || quotaReportSourceExpr(t, route.Args[len(route.Args)-1]) != "controller."+tc.handler {
					continue
				}
				registrations++
				require.Len(t, route.Args, 3)
				assert.Equal(t, tc.route, quotaReportSourceExpr(t, route.Args[0]))
				assert.Equal(t, "middleware.AdminAuth()", quotaReportSourceExpr(t, route.Args[1]))
			}
			assert.Equal(t, 1, registrations, "context propagation must not introduce a second or unauthenticated endpoint")
		})
	}
}

func TestAdminLogQueryBranchesUseCallerContext(t *testing.T) {
	for _, tc := range []struct {
		caller string
		callee string
	}{
		{"GetAllLogsWithContext", "getAllLogs"},
		{"getAllLogs", "LOG_DB.WithContext"},
		{"getAllLogs", "DB.WithContext"},
		{"SumUsedQuotaWithContext", "LOG_DB.WithContext"},
	} {
		t.Run(tc.caller+"/"+tc.callee, func(t *testing.T) {
			body := quotaReportSourceBody(t, "model/log.go", tc.caller)
			calls := quotaReportSourceCalls(t, body, tc.callee)
			require.Len(t, calls, 1)
			require.NotEmpty(t, calls[0].Args)
			assert.Equal(t, "ctx", quotaReportSourceExpr(t, calls[0].Args[0]))
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.Background"))
			assert.Empty(t, quotaReportSourceCalls(t, body, "context.WithoutCancel"))
			assert.Empty(t, quotaReportSourceCalls(t, body, "DB.Table"), "no detached channel enrichment query")
		})
	}
	list := quotaReportSourceBody(t, "model/log.go", "getAllLogs")
	counts := quotaReportSourceCalls(t, list, "logPageTotal")
	require.Len(t, counts, 1)
	require.Len(t, counts[0].Args, 2)
	assert.Equal(t, "tx", quotaReportSourceExpr(t, counts[0].Args[0]), "count must share the context-bearing page query")
	stat := quotaReportSourceBody(t, "model/log.go", "SumUsedQuotaWithContext")
	aggregates := quotaReportSourceCalls(t, stat, "SumUsedQuotaAt")
	require.Len(t, aggregates, 1)
	require.Len(t, aggregates[0].Args, 3)
	assert.Equal(t, "LOG_DB.WithContext(ctx)", quotaReportSourceExpr(t, aggregates[0].Args[0]))
	assert.Equal(t, "filter", quotaReportSourceExpr(t, aggregates[0].Args[1]))
	assert.Equal(t, "time.Now()", quotaReportSourceExpr(t, aggregates[0].Args[2]))
}

func TestAdminLogCanceledReadsDiscardPartialResults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		empty []string
	}{
		{"GetAllLogsWithContext", []string{"nil", "0"}},
		{"SumUsedQuotaWithContext", []string{"Stat{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := quotaReportSourceBody(t, "model/log.go", tc.name)
			require.GreaterOrEqual(t, len(body.List), 4)
			// The first guard avoids querying an already-canceled context; the
			// last guard also covers empty rows and cache-only enrichment.
			for _, index := range []int{0, len(body.List) - 2} {
				guard, ok := body.List[index].(*ast.IfStmt)
				require.True(t, ok)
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
				require.Len(t, result.Results, len(tc.empty)+1)
				for i, empty := range tc.empty {
					assert.Equal(t, empty, quotaReportSourceExpr(t, result.Results[i]))
				}
				assert.Equal(t, errName, quotaReportSourceExpr(t, result.Results[len(tc.empty)]))
			}
		})
	}
}

func TestAdminLogLegacyReadAPIsRemainAvailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		call string
	}{
		{"GetAllLogs", "GetAllLogsWithContext(context.Background(), filter, startIdx, num)"},
		{"SumUsedQuota", "SumUsedQuotaAt(LOG_DB, filter, time.Now())"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := quotaReportSourceBody(t, "model/log.go", tc.name)
			require.Len(t, body.List, 1)
			result, ok := body.List[0].(*ast.ReturnStmt)
			require.True(t, ok)
			require.Len(t, result.Results, 1)
			assert.Equal(t, tc.call, quotaReportSourceExpr(t, result.Results[0]))
		})
	}
}
