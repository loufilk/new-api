package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// Reproduce a large terminal prefix and an expanded partial index in an owned
// query-only fixture. These are differential input rows, not funded requests.
// The real-money 600-stream diagnostic is retained separately. Do not force a
// planner mode: exercise the actual default custom-to-generic decision.
func TestBillingAccountAdmissionPreparedBoundPostgres(t *testing.T) {
	admin, runtime, _ := billingAdmissionQualifiedPGFixture(t)
	for _, statement := range []string{
		`ALTER TABLE public.billing_finalizations ADD PRIMARY KEY(request_id)`,
		`CREATE INDEX admission_bound_open_user ON public.billing_finalizations(user_id)
 WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled'
 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'`,
		`INSERT INTO public.billing_finalizations
 SELECT 'history:'||pg_catalog.lpad(i::text,5,'0'),7,'wallet','held_v2',9,8
 FROM pg_catalog.generate_series(1,20000) i`,
		`UPDATE public.billing_finalizations SET state='settled'`,
		`VACUUM (ANALYZE) public.billing_finalizations`,
		`INSERT INTO public.billing_finalizations
 SELECT 'live:'||pg_catalog.lpad(i::text,5,'0'),7,'wallet','held_v2',9,8
 FROM pg_catalog.generate_series(1,600) i`,
		`ANALYZE public.billing_finalizations`,
		`INSERT INTO public.billing_account_admission_policies VALUES(7,true,768,10000,3)`,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	owner, policy := billingAdmissionSourceOwner(), ordinaryAdmissionPolicy()
	owner.RequestID = "live:00001"
	policy.MaxPending, policy.MaxReservedQuota = 768, 10000
	tx := runtime.WithContext(t.Context()).Begin()
	require.NoError(t, tx.Error)
	defer func() { require.NoError(t, tx.Rollback().Error) }()
	require.NoError(t, tx.Exec("SELECT id FROM public.users WHERE id=7 FOR UPDATE").Error)
	native, err := billingAccountAdmissionNativeTx(tx)
	require.NoError(t, err)
	var mode string
	require.NoError(t, native.QueryRowContext(t.Context(), "SHOW plan_cache_mode").Scan(&mode))
	require.Equal(t, "auto", mode)
	arguments := append([]any{pgx.QueryExecModeCacheStatement}, billingAccountAdmissionOutstandingArguments(owner, policy)...)
	for range 12 {
		var totals billingAccountAdmissionOutstandingTotals
		observed, err := scanBillingAccountAdmissionPolicyRow(t.Context(), native.QueryRowContext(t.Context(),
			billingAccountAdmissionQualifiedOutstandingSQL, arguments...), owner.UserID, totals.scanTargets()...)
		require.NoError(t, err)
		actual, valid := observed.validatedPolicy()
		require.True(t, valid)
		require.Equal(t, policy, actual)
		require.Equal(t, billingAccountAdmissionOutstandingTotals{count: 600, distinct: 600, current: 1, reserved: 5400}, totals)
		require.NoError(t, totals.check(owner, policy))
	}
	var statement string
	var fromSQL bool
	var generic, custom int64
	require.NoError(t, native.QueryRowContext(t.Context(), `SELECT name,from_sql,generic_plans,custom_plans
 FROM pg_catalog.pg_prepared_statements WHERE statement=$1`, billingAccountAdmissionQualifiedOutstandingSQL).
		Scan(&statement, &fromSQL, &generic, &custom))
	require.False(t, fromSQL)
	require.Positive(t, generic, "the regression must exercise an actual generic plan")
	require.EqualValues(t, 12, generic+custom)
	// EXECUTE observes that same server-side statement, rather than explaining
	// a new literal/custom query and assuming the cached plan would match it.
	query := fmt.Sprintf(`EXPLAIN (ANALYZE,BUFFERS,VERBOSE,TIMING OFF,FORMAT JSON)
 EXECUTE %s(7,769,%d,'live:00001','wallet','held_v2',9,8)`, pgx.Identifier{statement}.Sanitize(), common.MaxQuota)
	var encoded []byte
	require.NoError(t, native.QueryRowContext(t.Context(), query).Scan(&encoded))
	var plans []map[string]any
	require.NoError(t, common.Unmarshal(encoded, &plans))
	require.Len(t, plans, 1)
	var finalizationNodes []map[string]any
	var visit func(map[string]any)
	visit = func(node map[string]any) {
		if node["Relation Name"] == "billing_finalizations" {
			finalizationNodes = append(finalizationNodes, node)
		}
		if children, ok := node["Plans"].([]any); ok {
			for _, child := range children {
				if next, ok := child.(map[string]any); ok {
					visit(next)
				}
			}
		}
	}
	root, ok := plans[0]["Plan"].(map[string]any)
	require.True(t, ok)
	visit(root)
	require.NotEmpty(t, finalizationNodes)
	for _, node := range finalizationNodes {
		require.NotEqual(t, "billing_finalizations_pkey", node["Index Name"], "do not walk the ordered terminal-history prefix")
		if removed, ok := node["Rows Removed by Filter"].(float64); ok {
			require.Zero(t, removed, "terminal history must not be scanned and then filtered")
		}
	}
	t.Logf("prepared_bound plan_cache_mode=%s from_sql=false generic=%d custom=%d statement=%s plan=%s",
		mode, generic, custom, statement, encoded)
}
