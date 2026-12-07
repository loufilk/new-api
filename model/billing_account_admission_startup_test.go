package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingAdmissionStartupRequiresAvailableOffState(t *testing.T) {
	require.ErrorIs(t, CheckBillingAccountAdmissionStartup(t.Context(), nil, ""), ErrBillingAccountAdmissionUnavailable)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, CheckBillingAccountAdmissionStartup(ctx, DB, ""), ErrBillingAccountAdmissionUnavailable)
}

func TestBillingAdmissionStartupPostgresOffCannotHideEnrollment(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL TEST_MODEL_POSTGRES_DSN")
	}
	var absent bool
	require.NoError(t, DB.Raw(`SELECT to_regclass('public.billing_account_admission_policies') IS NULL
 AND to_regnamespace('newapi_account_admission_control_v1') IS NULL`).Scan(&absent).Error)
	require.True(t, absent, "startup fixture must never reuse an installed admission schema")
	require.NoError(t, CheckBillingAccountAdmissionStartup(t.Context(), DB, ""))
	for _, tc := range []struct {
		name string
		ddl  string
		want error
	}{
		{"empty policy", `CREATE TABLE public.billing_account_admission_policies(enabled boolean NOT NULL)`, nil},
		{"disabled policy", `CREATE TABLE public.billing_account_admission_policies(enabled boolean NOT NULL); INSERT INTO public.billing_account_admission_policies VALUES(false)`, nil},
		{"enabled policy", `CREATE TABLE public.billing_account_admission_policies(enabled boolean NOT NULL); INSERT INTO public.billing_account_admission_policies VALUES(false),(true)`, ErrBillingAccountAdmissionConfigurationRequired},
		{"row security", `CREATE TABLE public.billing_account_admission_policies(enabled boolean NOT NULL); INSERT INTO public.billing_account_admission_policies VALUES(true); ALTER TABLE public.billing_account_admission_policies ENABLE ROW LEVEL SECURITY; ALTER TABLE public.billing_account_admission_policies FORCE ROW LEVEL SECURITY; CREATE POLICY hidden ON public.billing_account_admission_policies USING(false)`, ErrBillingAccountAdmissionUnavailable},
		{"filtered view", `CREATE VIEW public.billing_account_admission_policies AS SELECT false AS enabled WHERE false`, ErrBillingAccountAdmissionUnavailable},
		{"nullable activation", `CREATE TABLE public.billing_account_admission_policies(enabled boolean); INSERT INTO public.billing_account_admission_policies VALUES(NULL)`, ErrBillingAccountAdmissionUnavailable},
		{"unknown activation type", `CREATE TABLE public.billing_account_admission_policies(enabled text NOT NULL); INSERT INTO public.billing_account_admission_policies VALUES('true')`, ErrBillingAccountAdmissionUnavailable},
		{"closed epoch without policy", `CREATE SCHEMA newapi_account_admission_control_v1`, ErrBillingAccountAdmissionConfigurationRequired},
		{"epoch with disabled policy", `CREATE SCHEMA newapi_account_admission_control_v1; CREATE TABLE public.billing_account_admission_policies(enabled boolean NOT NULL); INSERT INTO public.billing_account_admission_policies VALUES(false)`, ErrBillingAccountAdmissionConfigurationRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, DB.Exec(tc.ddl).Error)
			t.Cleanup(func() {
				if tc.name == "filtered view" {
					require.NoError(t, DB.Exec("DROP VIEW public.billing_account_admission_policies").Error)
				} else {
					require.NoError(t, DB.Exec("DROP TABLE IF EXISTS public.billing_account_admission_policies").Error)
				}
				require.NoError(t, DB.Exec("DROP SCHEMA IF EXISTS newapi_account_admission_control_v1").Error)
			})
			if tc.name == "row security" {
				var visible int64
				require.NoError(t, DB.Table("public.billing_account_admission_policies").Count(&visible).Error)
				assert.Zero(t, visible, "fixture must actually hide the enabled policy")
			}
			for range 2 {
				err := CheckBillingAccountAdmissionStartup(t.Context(), DB, "")
				if tc.want == nil {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, tc.want)
				}
			}
			var present bool
			require.NoError(t, DB.Raw(`SELECT to_regclass('public.billing_account_admission_policies') IS NOT NULL
 OR to_regnamespace('newapi_account_admission_control_v1') IS NOT NULL`).Scan(&present).Error)
			assert.True(t, present, "startup refusal preserves installed policy and epoch state")
		})
	}
}
