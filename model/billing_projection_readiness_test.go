package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingProjectionReadinessOffHasNoDatabaseDependency(t *testing.T) {
	for _, flag := range []string{"", "false", "TRUE", "0"} {
		t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", flag)
		require.NoError(t, CheckBillingProjectionProducerReady(nil, nil))
		require.NoError(t, CheckBillingProjectionProducerReady(nil, &gorm.DB{}))
	}
}

func TestBillingProjectionReadinessRejectsUnavailableOrCancelled(t *testing.T) {
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, db := range []*gorm.DB{nil, {}} {
		require.ErrorIs(t, CheckBillingProjectionProducerReady(ctx, db), ErrBillingProjectionReadiness)
		require.ErrorIs(t, CheckBillingProjectionWorkerReady(t.Context(), db), ErrBillingProjectionReadiness)
		require.ErrorIs(t, CheckBillingProjectionWorkerReady(nil, db), ErrBillingProjectionReadiness)
	}
}

func projectionReadyFixtureColumns() []projectionReadyColumn {
	var columns []projectionReadyColumn
	for table, fields := range projectionReadyV1 {
		for name, kind := range fields {
			columns = append(columns, projectionReadyColumn{table: table, name: name, kind: kind, notNull: true})
		}
	}
	return columns
}

func TestBillingProjectionReadinessV1ColumnIdentity(t *testing.T) {
	columns := projectionReadyFixtureColumns()
	require.True(t, validProjectionReadyColumns(columns))
	require.False(t, validProjectionReadyColumns(nil))
	require.False(t, validProjectionReadyColumns(columns[:17]))
	require.False(t, validProjectionReadyColumns(append(columns, columns[0])))
	for _, name := range []string{"nullable", "wrong type", "duplicate", "unknown table", "unknown field"} {
		t.Run(name, func(t *testing.T) {
			changed := append([]projectionReadyColumn(nil), columns...)
			switch name {
			case "nullable":
				changed[0].notNull = false
			case "wrong type":
				changed[0].kind = "text"
			case "duplicate":
				changed[0] = changed[1]
			case "unknown table":
				changed[0].table = "another_schema.billing_projection_events"
			case "unknown field":
				changed[0].name = "new_required_field"
			}
			require.False(t, validProjectionReadyColumns(changed))
		})
	}
}

// Uses only the existing disposable PG model harness after explicit caller
// authorization. This fixture is authored, not a claim that it has been run.
// No separate DSN, listener, data mutation or migration is hidden in readiness.
func TestBillingProjectionReadinessPostgresV1(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable TEST_MODEL_POSTGRES_DSN")
	}
	require.NoError(t, MigrateBillingProjection(t.Context(), DB))
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	require.NoError(t, CheckBillingProjectionProducerReady(t.Context(), DB))
	require.NoError(t, CheckBillingProjectionWorkerReady(t.Context(), DB))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, CheckBillingProjectionProducerReady(ctx, DB), ErrBillingProjectionReadiness)
}
