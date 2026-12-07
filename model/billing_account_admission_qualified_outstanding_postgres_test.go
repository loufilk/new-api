package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This isolated component fixture exercises the exact combined SQL with a
// real read-only policy role. It is separate from the malformed-row aggregate
// fixture and from the actual PG+HTTP dispatch fixture. The latter additionally
// proves the production epoch, funding, original Key and dispatch composition.
func billingAdmissionQualifiedPGFixture(t *testing.T) (*gorm.DB, *gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("TEST_ACCOUNT_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit owned loopback PG18.6 account-admission fixture")
	}
	require.Equal(t, "1", os.Getenv("ACCOUNT_ADMISSION_FIXTURE_OWNED"))
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "postgres", parsed.Scheme)
	require.Equal(t, "/postgres", parsed.Path)
	require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
	open := func(connection string) *gorm.DB {
		db, err := gorm.Open(postgres.New(postgres.Config{DSN: connection, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
		pool, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, pool.Close()) })
		return db
	}
	bootstrap := open(dsn)
	var version string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, "180006", version)
	var nonce [12]byte
	_, err = rand.Read(nonce[:])
	require.NoError(t, err)
	suffix := hex.EncodeToString(nonce[:])
	database, ownerRole, runtimeRole := "qa_combined_"+suffix, "qa_policy_"+suffix, "qa_reader_"+suffix
	for role, login := range map[string]string{ownerRole: "NOLOGIN", runtimeRole: "LOGIN"} {
		require.NoError(t, bootstrap.Exec("CREATE ROLE "+role+" "+login+" NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION").Error)
	}
	require.NoError(t, bootstrap.Exec("CREATE DATABASE "+database+" OWNER "+ownerRole).Error)
	t.Cleanup(func() {
		require.NoError(t, bootstrap.Exec("DROP DATABASE "+database+" WITH (FORCE)").Error)
		for _, role := range []string{runtimeRole, ownerRole} {
			require.NoError(t, bootstrap.Exec("DROP ROLE "+role).Error)
		}
	})
	parsed.Path = "/" + database
	admin := open(parsed.String())
	for _, statement := range []string{
		"REVOKE ALL ON DATABASE " + database + " FROM PUBLIC",
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + database + " TO " + runtimeRole,
		"GRANT USAGE ON SCHEMA public TO " + runtimeRole,
		`CREATE TABLE public.users(id bigint PRIMARY KEY)`,
		`INSERT INTO public.users VALUES(7)`,
		`CREATE TABLE public.billing_finalizations(request_id text,user_id bigint,source text,state text,pre_consumed bigint,source_held bigint)`,
		`CREATE TABLE public.billing_account_admission_policies(user_id bigint PRIMARY KEY,enabled boolean NOT NULL,max_pending integer NOT NULL,max_reserved_quota bigint NOT NULL,revision bigint NOT NULL)`,
		"ALTER TABLE public.billing_account_admission_policies OWNER TO " + ownerRole,
		"GRANT SELECT ON public.billing_finalizations,public.billing_account_admission_policies TO " + runtimeRole,
		"GRANT SELECT,UPDATE ON public.users TO " + runtimeRole,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	parsed.User = url.User(runtimeRole)
	return admin, open(parsed.String()), runtimeRole
}

func TestBillingAccountAdmissionQualifiedOutstandingPostgres(t *testing.T) {
	admin, runtime, role := billingAdmissionQualifiedPGFixture(t)
	owner, policy := billingAdmissionSourceOwner(), ordinaryAdmissionPolicy()
	owner.RequestID = "a_owner"
	current := admissionAggregatePGOwnerRow(owner)
	limit, unavailable := ErrBillingAccountAdmissionLimit, ErrBillingAccountAdmissionUnavailable
	type example struct {
		name     string
		rows     []admissionAggregatePGRow
		before   []string
		after    []string
		startTx  string
		readOnly bool
		want     error
	}
	examples := []example{
		{name: "one current", rows: []admissionAggregatePGRow{current}},
		{name: "exact cap", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 1, 7}}},
		{name: "conservative amount limit", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 1, 8}}, want: limit},
		{name: "zero amounts occupy pending", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 0, 0}, {"c_peer", 7, "wallet", BillingHeld, 0, 0}}, want: limit},
		{name: "current truncated beyond complete bound", rows: []admissionAggregatePGRow{{"0a_peer", 7, "wallet", BillingHeld, 0, 0}, {"0b_peer", 7, "wallet", BillingHeld, 0, 0}, {"0c_peer", 7, "wallet", BillingHeld, 0, 0}, current}, want: unavailable},
		{name: "NULL tail outranks limit", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 100, 100}, {"c_bad", 7, "wallet", nil, 0, 0}}, want: unavailable},
		{name: "NULL held amount is not zero", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 0, nil}}, want: unavailable},
		{name: "duplicate current", rows: []admissionAggregatePGRow{current, current}, want: unavailable},
		{name: "missing current", rows: []admissionAggregatePGRow{{"b_peer", 7, "wallet", BillingHeld, 9, 8}}, want: unavailable},
		{name: "different original amount", rows: []admissionAggregatePGRow{{owner.RequestID, 7, "wallet", BillingHeld, 8, 8}}, want: unavailable},
		{name: "unsupported source", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "subscription", BillingHeld, 0, 0}}, want: unavailable},
		{name: "untrimmed Unicode ID", rows: []admissionAggregatePGRow{current, {"b_peer\u3000", 7, "wallet", BillingHeld, 0, 0}}, want: unavailable},
		{name: "ID bytes exceed bound", rows: []admissionAggregatePGRow{current, {strings.Repeat("界", 22), 7, "wallet", BillingHeld, 0, 0}}, want: unavailable},
		{name: "wrong terminal case is not hidden", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", "SETTLED", 0, 0}}, want: unavailable},
		{name: "non deterministic ID collation cannot merge owners", rows: []admissionAggregatePGRow{current, {"A_OWNER", 7, "wallet", BillingHeld, 7, 7}},
			before: []string{`CREATE COLLATION public.combined_ci(provider=icu,locale='und-u-ks-level2',deterministic=false)`, `ALTER TABLE public.billing_finalizations ALTER COLUMN request_id TYPE text COLLATE public.combined_ci`},
			after:  []string{`ALTER TABLE public.billing_finalizations ALTER COLUMN request_id TYPE text COLLATE pg_catalog."C"`, `DROP COLLATION public.combined_ci`}},
		{name: "non deterministic state collation cannot hide unknown state", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", "SETTLED", 0, 0}},
			before: []string{`CREATE COLLATION public.combined_ci(provider=icu,locale='und-u-ks-level2',deterministic=false)`, `ALTER TABLE public.billing_finalizations ALTER COLUMN state TYPE text COLLATE public.combined_ci`},
			after:  []string{`ALTER TABLE public.billing_finalizations ALTER COLUMN state TYPE text COLLATE pg_catalog."C"`, `DROP COLLATION public.combined_ci`}, want: unavailable},
		{name: "missing policy", rows: []admissionAggregatePGRow{current}, before: []string{"DELETE FROM public.billing_account_admission_policies"}, want: unavailable},
		{name: "disabled policy", rows: []admissionAggregatePGRow{current}, before: []string{"UPDATE public.billing_account_admission_policies SET enabled=false"}, want: unavailable},
		{name: "stale revision and over cap", rows: []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 100, 100}}, before: []string{"UPDATE public.billing_account_admission_policies SET revision=4"}, want: unavailable},
		{name: "changed cap", rows: []admissionAggregatePGRow{current}, before: []string{"UPDATE public.billing_account_admission_policies SET max_pending=3"}, want: unavailable},
		{name: "policy RLS hides enabled row", rows: []admissionAggregatePGRow{current},
			before: []string{"ALTER TABLE public.billing_account_admission_policies ENABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_account_admission_policies FORCE ROW LEVEL SECURITY"},
			after:  []string{"ALTER TABLE public.billing_account_admission_policies DISABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_account_admission_policies NO FORCE ROW LEVEL SECURITY"}, want: unavailable},
		{name: "owner RLS hides outstanding rows", rows: []admissionAggregatePGRow{current},
			before: []string{"ALTER TABLE public.billing_finalizations ENABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_finalizations FORCE ROW LEVEL SECURITY"},
			after:  []string{"ALTER TABLE public.billing_finalizations DISABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_finalizations NO FORCE ROW LEVEL SECURITY"}, want: unavailable},
		{name: "policy write privilege", rows: []admissionAggregatePGRow{current},
			before: []string{"GRANT UPDATE ON public.billing_account_admission_policies TO " + role},
			after:  []string{"REVOKE UPDATE ON public.billing_account_admission_policies FROM " + role}, want: unavailable},
		{name: "policy column write privilege", rows: []admissionAggregatePGRow{current},
			before: []string{"GRANT UPDATE(revision) ON public.billing_account_admission_policies TO " + role},
			after:  []string{"REVOKE UPDATE(revision) ON public.billing_account_admission_policies FROM " + role}, want: unavailable},
		{name: "policy SELECT revoked", rows: []admissionAggregatePGRow{current},
			before: []string{"REVOKE SELECT ON public.billing_account_admission_policies FROM " + role},
			after:  []string{"GRANT SELECT ON public.billing_account_admission_policies TO " + role}, want: unavailable},
		{name: "policy shape changed", rows: []admissionAggregatePGRow{current},
			before: []string{"ALTER TABLE public.billing_account_admission_policies ADD COLUMN extra bigint"},
			after:  []string{"ALTER TABLE public.billing_account_admission_policies DROP COLUMN extra"}, want: unavailable},
		{name: "policy relation missing", rows: []admissionAggregatePGRow{current},
			before: []string{"ALTER TABLE public.billing_account_admission_policies RENAME TO hidden_policy"},
			after:  []string{"ALTER TABLE public.hidden_policy RENAME TO billing_account_admission_policies"}, want: unavailable},
		{name: "wrong isolation", rows: []admissionAggregatePGRow{current}, startTx: "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ", want: unavailable},
		{name: "read only session", rows: []admissionAggregatePGRow{current}, startTx: "SET TRANSACTION READ ONLY", readOnly: true, want: unavailable},
	}
	for _, tc := range examples {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, admin.Exec("TRUNCATE public.billing_finalizations,public.billing_account_admission_policies").Error)
			require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies VALUES(7,true,2,16,3)").Error)
			for _, row := range tc.rows {
				require.NoError(t, admin.Exec("INSERT INTO public.billing_finalizations VALUES(?,?,?,?,?,?)",
					row.requestID, row.userID, row.source, row.state, row.preConsumed, row.sourceHeld).Error)
			}
			for _, statement := range tc.before {
				require.NoError(t, admin.Exec(statement).Error)
			}
			t.Cleanup(func() {
				for _, statement := range tc.after {
					require.NoError(t, admin.Exec(statement).Error)
				}
			})
			checks := []func(*gorm.DB) error{
				func(tx *gorm.DB) error { return checkOrdinaryBillingAccountAdmissionTx(tx, owner, policy) },
				// Retain the previous two-statement implementation as an
				// independent composition reference on the same actual rows.
				func(tx *gorm.DB) error { return checkBillingAccountAdmissionWithPolicyTx(tx, owner, &policy) },
			}
			for _, check := range checks {
				tx := runtime.WithContext(t.Context()).Begin()
				require.NoError(t, tx.Error)
				if tc.startTx != "" {
					require.NoError(t, tx.Exec(tc.startTx).Error)
				}
				if !tc.readOnly {
					// Positive calls preserve the original financial-user lock.
					require.NoError(t, tx.Exec("SELECT id FROM public.users WHERE id=7 FOR UPDATE").Error)
				}
				err := check(tx)
				if tc.want == nil {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, tc.want)
					require.Equal(t, errors.Is(tc.want, limit), errors.Is(err, limit))
				}
				require.NoError(t, tx.Rollback().Error)
			}
		})
	}
	t.Run("cancelled read stays unavailable", func(t *testing.T) {
		tx := runtime.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, checkOrdinaryBillingAccountAdmissionTx(tx.WithContext(ctx), owner, policy), unavailable)
	})
}
