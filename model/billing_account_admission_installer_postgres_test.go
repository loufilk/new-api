package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Exercise the shipped psql installer and read-only verifier as the intended
// installer and restricted runtime LOGINs. This opt-in fixture creates an empty,
// random database from the application's models; it never adopts or cleans an
// existing database.
func TestBillingAccountAdmissionInstallerPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_ACCOUNT_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit owned PG18.6 account-admission fixture")
	}
	require.Equal(t, "1", os.Getenv("ACCOUNT_ADMISSION_FIXTURE_OWNED"))
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "postgres", parsed.Scheme)
	require.Equal(t, "/postgres", parsed.Path)
	require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
	require.NotEmpty(t, parsed.Port())
	psql := os.Getenv("TEST_ACCOUNT_ADMISSION_PSQL")
	require.True(t, filepath.IsAbs(psql), "pin the fixture psql binary explicitly")
	info, err := os.Stat(psql)
	require.NoError(t, err)
	require.False(t, info.IsDir())
	upgrade, err := filepath.Abs("../ops/upgrade")
	require.NoError(t, err)
	open := func(t *testing.T, connection string) *gorm.DB {
		t.Helper()
		db, openErr := gorm.Open(postgres.New(postgres.Config{DSN: connection, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, openErr)
		return db
	}
	closeDB := func(t *testing.T, db *gorm.DB) {
		t.Helper()
		pool, poolErr := db.DB()
		require.NoError(t, poolErr)
		require.NoError(t, pool.Close())
	}
	bootstrap := open(t, dsn)
	t.Cleanup(func() { closeDB(t, bootstrap) })
	var version, systemID string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, "180006", version)
	require.NoError(t, bootstrap.Raw("SELECT system_identifier::text FROM pg_catalog.pg_control_system()").Scan(&systemID).Error)
	var nonce [16]byte
	_, err = rand.Read(nonce[:])
	require.NoError(t, err)
	id := hex.EncodeToString(nonce[:])
	database := "newapi_aa_" + id
	installer, policy, runtime := "newapi_aa_install_"+id, "newapi_aa_policy_"+id, "newapi_aa_runtime_"+id
	roles := []string{}
	createdDatabase := false
	t.Cleanup(func() {
		if createdDatabase {
			require.NoError(t, bootstrap.Exec("DROP DATABASE "+database+" WITH (FORCE)").Error)
		}
		for _, role := range roles {
			require.NoError(t, bootstrap.Exec("DROP ROLE "+role).Error)
		}
	})
	for _, role := range []string{runtime, policy, installer} {
		login := "LOGIN"
		if role == policy {
			login = "NOLOGIN"
		}
		require.NoError(t, bootstrap.Exec("CREATE ROLE "+role+" "+login+" NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION").Error)
		roles = append(roles, role)
	}
	require.NoError(t, bootstrap.Exec("CREATE DATABASE "+database+" OWNER "+installer).Error)
	createdDatabase = true
	require.NoError(t, bootstrap.Exec("COMMENT ON DATABASE "+database+" IS 'newapi-admission-isolated-v1:"+id+"'").Error)
	fixtureURL := *parsed
	fixtureURL.Path = "/" + database
	withAdmin := func(t *testing.T, action func(*gorm.DB)) {
		t.Helper()
		db := open(t, fixtureURL.String())
		defer closeDB(t, db)
		action(db)
	}
	withAdmin(t, func(db *gorm.DB) {
		for _, statement := range []string{
			"REVOKE ALL ON DATABASE " + database + " FROM PUBLIC",
			"REVOKE ALL ON SCHEMA public FROM PUBLIC",
			"GRANT CONNECT ON DATABASE " + database + " TO " + runtime,
			"GRANT USAGE ON SCHEMA public TO " + runtime,
			"GRANT USAGE,CREATE ON SCHEMA public TO " + policy,
			"GRANT " + policy + " TO " + installer + " WITH SET TRUE, INHERIT FALSE, ADMIN FALSE",
			"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC",
			"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO " + installer,
		} {
			require.NoError(t, db.Exec(statement).Error)
		}
	})
	installerURL := fixtureURL
	installerURL.User = url.User(installer)
	base := open(t, installerURL.String())
	func() {
		defer closeDB(t, base)
		require.NoError(t, base.AutoMigrate(&User{}, &Token{}, &BillingFinalization{}, &BalanceLedgerOperation{}, &BalanceLedger{}))
	}()
	invoke := func(t *testing.T, role, script, expectedFailure string) {
		t.Helper()
		connection := fixtureURL
		connection.User = url.User(role)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, psql, connection.String(), "-X", "-w", "-v", "ON_ERROR_STOP=1",
			"-v", "admission_fixture_id="+id, "-v", "admission_fixture_port="+parsed.Port(),
			"-v", "admission_system_identifier="+systemID, "-f", filepath.Join(upgrade, script))
		command.Env = append(os.Environ(), "PGCONNECT_TIMEOUT=3")
		output, runErr := command.CombinedOutput()
		t.Logf("script=%s role=%s\n%s", script, role, output)
		if expectedFailure == "" {
			require.NoError(t, runErr, "%s", output)
		} else {
			require.Error(t, runErr)
			require.Contains(t, string(output), expectedFailure)
		}
	}
	type observation struct {
		PolicyOID        int64 `gorm:"column:policy_oid"`
		IndexOID         int64 `gorm:"column:index_oid"`
		Keys, Attributes int
		PolicyRows       int64
		Definition       string
	}
	observe := func(t *testing.T) observation {
		t.Helper()
		var got observation
		withAdmin(t, func(db *gorm.DB) {
			require.NoError(t, db.Raw(`SELECT 'public.billing_account_admission_policies'::regclass::oid::bigint AS policy_oid,
 i.indexrelid::bigint AS index_oid,i.indnkeyatts AS keys,i.indnatts AS attributes,
 (SELECT count(*) FROM public.billing_account_admission_policies) AS policy_rows,
 pg_get_indexdef(i.indexrelid) AS definition
 FROM pg_catalog.pg_index i WHERE i.indexrelid='public.idx_billing_finalizations_admission_open_user_req'::regclass`).Scan(&got).Error)
			for _, table := range []string{"users", "tokens", "billing_finalizations", "balance_ledger_operations", "balance_ledger"} {
				var rows int64
				require.NoError(t, db.Table(table).Count(&rows).Error)
				require.Zero(t, rows)
			}
		})
		require.Positive(t, got.PolicyOID)
		require.Positive(t, got.IndexOID)
		require.Zero(t, got.PolicyRows)
		return got
	}
	var installed observation
	if !t.Run("fresh_install_then_duplicate_refused_without_mutation", func(t *testing.T) {
		invoke(t, installer, "billing-account-admission-install-v1.sql", "")
		installed = observe(t)
		require.Equal(t, 1, installed.Keys)
		require.Equal(t, 1, installed.Attributes)
		invoke(t, installer, "billing-account-admission-install-v1.sql", "unexpected financial relations or pre-existing admission objects")
		require.Equal(t, installed, observe(t))
	}) {
		return
	}
	withAdmin(t, func(db *gorm.DB) {
		for _, statement := range []string{
			"REVOKE " + policy + " FROM " + installer,
			"REVOKE CREATE ON SCHEMA public FROM " + policy,
			"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM " + installer,
			"ALTER ROLE " + installer + " NOLOGIN",
		} {
			require.NoError(t, db.Exec(statement).Error)
		}
	})
	if !t.Run("sealed_runtime_verifies_exact_user_key", func(t *testing.T) {
		invoke(t, runtime, "billing-account-admission-verify-v1.sql", "")
		require.Equal(t, installed, observe(t))
	}) {
		return
	}
	t.Run("sealed_runtime_refuses_old_covering_shape", func(t *testing.T) {
		withAdmin(t, func(db *gorm.DB) {
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("DROP INDEX public.idx_billing_finalizations_admission_open_user_req").Error; err != nil {
					return err
				}
				return tx.Exec(`CREATE INDEX idx_billing_finalizations_admission_open_user_req
 ON public.billing_finalizations(user_id,request_id) INCLUDE(source,state,pre_consumed,source_held)
 WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'`).Error
			}))
		})
		oldShape := observe(t)
		require.Equal(t, 2, oldShape.Keys)
		require.Equal(t, 6, oldShape.Attributes)
		invoke(t, runtime, "billing-account-admission-verify-v1.sql", "actual runtime did not observe the expected empty policy and index")
		require.Equal(t, oldShape, observe(t), "read-only rejection must leave the old index and policy intact")
		withAdmin(t, func(db *gorm.DB) {
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("DROP INDEX public.idx_billing_finalizations_admission_open_user_req").Error; err != nil {
					return err
				}
				return tx.Exec(installed.Definition).Error
			}))
		})
		invoke(t, runtime, "billing-account-admission-verify-v1.sql", "")
		restored := observe(t)
		require.Equal(t, installed.Definition, restored.Definition)
		require.Equal(t, installed.PolicyOID, restored.PolicyOID)
		t.Logf("fixture=%s policy_oid=%d initial_index_oid=%d rejected_index_oid=%d restored_index_oid=%d", database, installed.PolicyOID, installed.IndexOID, oldShape.IndexOID, restored.IndexOID)
	})
}
