//go:build core_upgrade_qa

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This helper only prepares the existing, empty loopback coreupgrade fixture.
// It creates no financial history, modifies no production admission seal and
// never grants an analytical consumer wallet/Key write authority.
func runProjectionFixture(phase, outputPath string) error {
	if (phase != "projection-prepare" && phase != "projection-runtime") ||
		!filepath.IsAbs(outputPath) || os.Getenv("QA_ANALYTICS_PROFILE") != "pg-ch-v1" {
		return errors.New("invalid isolated projection phase or output")
	}
	if _, err := os.Lstat(outputPath); !errors.Is(err, os.ErrNotExist) {
		return errors.New("projection output must be new")
	}
	binary, err := os.Open(os.Getenv("QA_BINARY"))
	if err != nil {
		return errors.New("candidate executable unavailable")
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, binary)
	closeErr := binary.Close()
	if copyErr != nil || closeErr != nil {
		return errors.New("candidate executable digest unavailable")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var systemID string
	var databaseOID int64
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, statement := range []string{"SET LOCAL lock_timeout='1s'", "SET LOCAL statement_timeout='35s'"} {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		var qualified bool
		if err := tx.Raw(`SELECT coalesce(current_database()='coreupgrade' AND session_user='qa' AND current_user='qa'
 AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port()=56561
 AND current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
 AND current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'
 AND current_setting('full_page_writes')='on' AND current_setting('max_prepared_transactions')='0'
 AND NOT EXISTS(SELECT 1 FROM pg_prepared_xacts)
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND datname=current_database())
 AND NOT EXISTS(SELECT 1 FROM public.billing_finalizations)
 AND NOT EXISTS(SELECT 1 FROM public.balance_ledger)
 AND NOT EXISTS(SELECT 1 FROM public.balance_ledger_operations)
 AND (SELECT count(*) FROM public.users WHERE id IN (5301,5302) AND username IN ('coreqa_hot','coreqa_control'))=2
 AND NOT EXISTS(SELECT 1 FROM public.users WHERE id NOT IN (1,5301,5302))
 AND (SELECT count(*) FROM public.tokens WHERE id IN (5401,5402))=2
 AND (SELECT count(*) FROM public.tokens)=2
 AND EXISTS(SELECT 1 FROM public.channels WHERE id=5501 AND base_url='http://127.0.0.1:56564' AND key='synthetic-mock-no-provider')
 AND EXISTS(SELECT 1 FROM public.core_im21_schema_receipts WHERE role='primary' AND binary_sha256=?),false)`, digest).Row().Scan(&qualified); err != nil || !qualified {
			return errors.New("projection fixture identity, durable PG18.6, offline state or candidate receipt differs")
		}
		if err := tx.Raw(`SELECT system_identifier::text,(SELECT oid::bigint FROM pg_database WHERE datname=current_database()) FROM pg_control_system()`).Row().Scan(&systemID, &databaseOID); err != nil {
			return err
		}
		if phase == "projection-prepare" {
			if err := tx.Raw(`SELECT d.datdba=r.oid AND r.rolcanlogin AND NOT r.rolsuper
 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname LIKE 'billing_projection_%')
 FROM pg_database d JOIN pg_roles r ON r.rolname='newapi_legacy_runtime' WHERE d.datname=current_database()`).Row().Scan(&qualified); err != nil || !qualified {
				return errors.New("projection preparation requires the real legacy owner and absent projection schema")
			}
			if err := tx.Exec("SET LOCAL ROLE newapi_legacy_runtime").Error; err != nil {
				return err
			}
			// Run the existing additive migrations twice before the credential handoff.
			for range 2 {
				if err := model.MigrateBillingProjection(ctx, tx); err != nil {
					return err
				}
				if err := model.MigrateBillingProjectionDelivery(ctx, tx); err != nil {
					return err
				}
			}
			return nil
		}
		if err := tx.Raw(`SELECT d.datdba=owner.oid AND NOT owner.rolcanlogin AND NOT legacy.rolcanlogin
 AND 5=(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'
 AND c.relname IN ('billing_projection_events','billing_projection_applied','billing_projection_buckets','billing_projection_sinks','billing_projection_deliveries')
 AND c.relowner=owner.oid AND c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity)
 AND NOT EXISTS(SELECT 1 FROM billing_projection_events) AND NOT EXISTS(SELECT 1 FROM billing_projection_applied)
 AND NOT EXISTS(SELECT 1 FROM billing_projection_buckets) AND NOT EXISTS(SELECT 1 FROM billing_projection_sinks)
 AND NOT EXISTS(SELECT 1 FROM billing_projection_deliveries)
 AND NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname IN ('newapi_projection_worker','newapi_projection_exporter','newapi_projection_reader'))
 FROM pg_database d JOIN pg_roles owner ON owner.rolname='newapi_core_data_owner'
 JOIN pg_roles legacy ON legacy.rolname='newapi_legacy_runtime' WHERE d.datname=current_database()`).Row().Scan(&qualified); err != nil || !qualified {
			return errors.New("projection runtime requires empty migrated tables and completed real writer retirement")
		}
		for _, statement := range []string{
			"CREATE ROLE newapi_projection_worker LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION CONNECTION LIMIT 2",
			"CREATE ROLE newapi_projection_exporter LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION CONNECTION LIMIT 2",
			"CREATE ROLE newapi_projection_reader LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION CONNECTION LIMIT 2",
			"GRANT CONNECT ON DATABASE coreupgrade TO newapi_projection_worker,newapi_projection_exporter,newapi_projection_reader",
			"GRANT USAGE ON SCHEMA public TO newapi_projection_worker,newapi_projection_exporter,newapi_projection_reader",
			"REVOKE ALL ON billing_projection_events,billing_projection_applied,billing_projection_buckets,billing_projection_sinks,billing_projection_deliveries FROM newapi_core_runtime",
			"GRANT SELECT,INSERT ON billing_projection_events TO newapi_core_runtime",
			"GRANT SELECT,UPDATE ON billing_projection_events TO newapi_projection_worker",
			"GRANT SELECT,INSERT ON billing_projection_applied TO newapi_projection_worker",
			"GRANT SELECT,INSERT,UPDATE ON billing_projection_buckets TO newapi_projection_worker",
			"GRANT SELECT ON billing_projection_events TO newapi_projection_exporter",
			"GRANT SELECT,INSERT ON billing_projection_sinks TO newapi_projection_exporter",
			"GRANT SELECT,INSERT,UPDATE ON billing_projection_deliveries TO newapi_projection_exporter",
			"GRANT SELECT ON billing_finalizations,billing_projection_events,billing_projection_applied,billing_projection_buckets,billing_projection_sinks,billing_projection_deliveries TO newapi_projection_reader",
		} {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	roles := []string{}
	if phase == "projection-runtime" {
		for _, role := range []string{"newapi_projection_worker", "newapi_projection_exporter", "newapi_projection_reader"} {
			db, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://" + role + "@127.0.0.1:56561/coreupgrade?sslmode=disable", PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			if err != nil {
				return errors.New("analytical runtime login failed")
			}
			pool, err := db.DB()
			if err != nil {
				return err
			}
			var valid bool
			err = db.WithContext(ctx).Raw(`SELECT current_user=? AND session_user=current_user
 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls OR r.rolreplication)
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid OR roleid=r.oid)
 AND NOT has_database_privilege(current_database(),'CREATE,TEMP') AND NOT has_schema_privilege('public','CREATE')
 AND NOT EXISTS(SELECT 1 FROM unnest(ARRAY['users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations']) f(name)
 WHERE has_table_privilege(f.name,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 OR has_any_column_privilege(f.name,'INSERT,UPDATE,REFERENCES'))
 AND NOT EXISTS(SELECT 1 FROM pg_class WHERE relowner=r.oid)
 AND has_table_privilege('billing_projection_events','SELECT')
 FROM pg_roles r WHERE r.rolname=current_user`, role).Row().Scan(&valid)
			closeErr := pool.Close()
			if err != nil || closeErr != nil || !valid {
				return errors.New("analytical role has unexpected financial or schema authority")
			}
			roles = append(roles, role)
		}
	}
	raw, err := common.Marshal(map[string]any{"schema": "coreqa-projection-fixture-v1", "phase": phase, "system_identifier": systemID,
		"database_oid": databaseOID, "candidate_sha256": digest, "roles": roles, "financial_rows_created": 0})
	if err != nil {
		return err
	}
	return os.WriteFile(outputPath, raw, 0600)
}
