//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/projectiontestpg"
	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// Shared only by explicitly selected QA binaries. This extraction preserves the
// original model-test config, preflight, and optional admission checks exactly.
// Nothing invokes it from application startup; importing model cannot connect.
const billingAccountAdmissionQAEnv = "TEST_BILLING_ACCOUNT_ADMISSION_QA"
const billingAccountAdmissionQAValue = "original-wallet-selected-only"

// This opt-in is only read by the already dedicated, exactly selected PG
// fixture. It cannot arm an application or supply a production policy.
func billingAccountAdmissionQASelection() bool {
	value := os.Getenv(billingAccountAdmissionQAEnv)
	return value == "" || value == billingAccountAdmissionQAValue
}

func billingAccountAdmissionQAPreflight(tx *gorm.DB) error {
	if os.Getenv(billingAccountAdmissionQAEnv) == "" {
		return nil
	}
	if !billingAccountAdmissionQASelection() {
		return errBillingAccountAdmissionUnqualified
	}
	if err := checkBillingAccountAdmissionCatalogTx(tx); err != nil {
		return err
	}
	var matches bool
	row := tx.Raw(`SELECT count(*)=2 AND bool_and(user_id IN (1,2) AND enabled
 AND max_pending=1 AND max_reserved_quota=100 AND revision=1)
 FROM public.billing_account_admission_policies`).Row()
	if row == nil || row.Scan(&matches) != nil || !matches {
		return errBillingAccountAdmissionUnqualified
	}
	return nil
}

const (
	scopedOriginalPGFixtureDatabase = "newapi_scoped_original_qa"
	scopedOriginalPGFixtureLogin    = "newapi_scoped_original_runtime"
)

var errScopedOriginalPGFixture = errors.New("scoped original PG fixture refused")

// A strict selector is required before a connection or TestMain migration.
// This is never a generic or API test runner. The dedicated runtime cannot
// install schemas or roles. It connects only to an independently prepared,
// exclusive, no-egress disposable PostgreSQL 18.6 cluster.
func scopedOriginalPGConfig() (*pgx.ConnConfig, scopedChatWriterExpectation, error) {
	var expected scopedChatWriterExpectation
	fail := func() (*pgx.ConnConfig, scopedChatWriterExpectation, error) {
		return nil, scopedChatWriterExpectation{}, errScopedOriginalPGFixture
	}
	if !billingAccountAdmissionQASelection() {
		return fail()
	}
	if os.Getenv(scopedoriginalpgqa.OptInEnvironment) != scopedoriginalpgqa.OptInValue ||
		os.Getenv("TEST_MODEL_POSTGRES_DSN") != "" || os.Getenv("TEST_MODEL_MYSQL_DSN") != "" ||
		os.Getenv("TEST_LANE_OUTER_COMMIT") != "" || os.Getenv(projectiontestpg.OptInEnv) != "" ||
		os.Getenv("SQL_DSN") != "" || os.Getenv("LOG_SQL_DSN") != "" || os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") == "true" {
		return fail()
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") {
			return fail() // no inherited service, options, target, password or fallback
		}
	}
	dsn := os.Getenv("TEST_SCOPED_CHAT_RUNTIME_DSN")
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgresql" || u.User == nil || u.User.Username() != scopedOriginalPGFixtureLogin ||
		u.Hostname() != "127.0.0.1" || u.Path != "/"+scopedOriginalPGFixtureDatabase || u.RawPath != "" ||
		u.RawQuery != "sslmode=disable" || u.Fragment != "" || u.Opaque != "" {
		return fail()
	}
	password, present := u.User.Password()
	port, portErr := strconv.ParseUint(u.Port(), 10, 16)
	if !present || len(password) < 32 || len(password) > 128 || portErr != nil || port < 1024 ||
		u.Host != net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10)) {
		return fail()
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Port != uint16(port) || cfg.User != scopedOriginalPGFixtureLogin ||
		cfg.Database != scopedOriginalPGFixtureDatabase || cfg.Password != password || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return fail()
	}
	expected.systemID = os.Getenv("TEST_SCOPED_CHAT_PG_SYSTEM_ID")
	for _, value := range []struct {
		key string
		dst *int64
	}{
		{"TEST_SCOPED_CHAT_PG_DATABASE_OID", &expected.databaseOID}, {"TEST_SCOPED_CHAT_PG_LOGIN_OID", &expected.loginOID},
		{"TEST_SCOPED_CHAT_PG_CONTROL_OWNER_OID", &expected.ownerOID}, {"TEST_SCOPED_CHAT_PG_GENERATION", &expected.generation},
	} {
		raw := os.Getenv(value.key)
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || strconv.FormatInt(parsed, 10) != raw {
			return fail()
		}
		*value.dst = parsed
	}
	rawNonce := os.Getenv("TEST_SCOPED_CHAT_PG_FENCE_NONCE")
	decoded, err := hex.DecodeString(rawNonce)
	if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != rawNonce {
		return fail()
	}
	copy(expected.nonce[:], decoded)
	if !expected.valid() {
		return fail()
	}
	cfg.ConnectTimeout = 2 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.RuntimeParams = map[string]string{"application_name": "newapi_scoped_original_fixture", "search_path": "public", "statement_timeout": "3000", "lock_timeout": "1000"}
	return cfg, expected, nil
}

func scopedOriginalPGPreflight(tx *gorm.DB, cfg *pgx.ConnConfig, lifetime context.Context, expected scopedChatWriterExpectation) error {
	if err := checkScopedChatWriterTx(lifetime, tx, expected); err != nil {
		return errScopedOriginalPGFixture
	}
	if err := billingAccountAdmissionQAPreflight(tx); err != nil {
		return errScopedOriginalPGFixture
	}
	var plainTargets bool
	// Inspect exact relation kinds and row-visibility settings BEFORE any
	// apparent empty-table read. A policy, view, partition/inheritance parent,
	// or runtime-owned relation must not mask data.
	err := tx.Raw(`SELECT pg_catalog.count(*)=9 AND pg_catalog.bool_and(c.relkind='r' AND c.relpersistence='p'
 AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity AND NOT pg_catalog.row_security_active(c.oid)
 AND c.relowner<>r.oid AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid))
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_roles r ON r.rolname=session_user
 WHERE n.nspname='public' AND c.relname IN ('users','tokens','balance_ledger','balance_ledger_operations',
 'billing_finalizations','scoped_chat_dispatches_v1','scoped_chat_original_qa_manifest','options','channels')`).Row().Scan(&plainTargets)
	if err != nil || !plainTargets {
		return errScopedOriginalPGFixture
	}
	var ok bool
	// The independent installer owns the manifest and all schema. The
	// runtime may read the attestation marker but cannot change or replace it.
	// Independently pin role/system/database/generation using the exact guard
	// above. A marker or environment declaration alone is not authority.
	err = tx.Raw(`SELECT pg_catalog.current_database()=? AND current_user=? AND session_user=?
 AND pg_catalog.inet_server_addr()='127.0.0.1'::pg_catalog.inet AND pg_catalog.inet_server_port()=?
 AND NOT pg_catalog.pg_is_in_recovery() AND pg_catalog.current_setting('max_prepared_transactions')='0'
 AND pg_catalog.current_schemas(true)=ARRAY['pg_catalog','public']::pg_catalog.name[]
 AND NOT pg_catalog.has_schema_privilege(current_user, 'public', 'CREATE')
 AND NOT pg_catalog.has_database_privilege(current_user, pg_catalog.current_database(), 'CREATE,TEMPORARY')
 AND EXISTS (SELECT 1 FROM public.scoped_chat_original_qa_manifest WHERE fixture='newapi_scoped_original_owner_v1' AND scope='empty_fixture')
 AND NOT pg_catalog.has_table_privilege(current_user, 'public.scoped_chat_original_qa_manifest', 'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND NOT pg_catalog.has_any_column_privilege(current_user, 'public.scoped_chat_original_qa_manifest', 'INSERT,UPDATE,REFERENCES')
 AND (SELECT count(*) FROM pg_catalog.pg_stat_activity WHERE datname=pg_catalog.current_database() AND backend_type='client backend')=1
 AND NOT EXISTS (SELECT 1 FROM public.users)
 AND NOT EXISTS (SELECT 1 FROM public.tokens)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger_operations)
 AND NOT EXISTS (SELECT 1 FROM public.billing_finalizations)
 AND NOT EXISTS (SELECT 1 FROM public.scoped_chat_dispatches_v1)
 AND NOT EXISTS (SELECT 1 FROM public.channels)
 AND NOT EXISTS (SELECT 1 FROM public.options WHERE key='GroupConfigVersion')`, cfg.Database, cfg.User, cfg.User, int(cfg.Port)).Row().Scan(&ok)
	if err != nil || !ok {
		return errScopedOriginalPGFixture
	}
	return nil
}
