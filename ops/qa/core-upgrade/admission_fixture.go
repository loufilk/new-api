//go:build core_upgrade_qa

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const coreAdmissionRuntimeDSN = "postgres://newapi_core_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable"

// runAdmissionFixture provisions an offline handoff in the existing disposable
// core-upgrade campaign. The actual old bootstrap/migrator login is retired;
// neither an unrelated fake retired role nor a test-only sender is introduced.
// This helper deliberately does not relax the standalone closed installer or
// provide an operational way to activate a production epoch.
func runAdmissionFixture(outputPath string) (resultErr error) {
	const fixtureDSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
	if os.Getenv("SQL_DSN") != fixtureDSN || os.Getenv("QA_SEED_ACTION") != "admission" || model.DB == nil {
		return errors.New("admission fixture requires the existing isolated coreupgrade seed connection")
	}
	sourceRoot, binaryPath := os.Getenv("QA_SOURCE_ROOT"), os.Getenv("QA_BINARY")
	if !filepath.IsAbs(sourceRoot) || !filepath.IsAbs(binaryPath) || !filepath.IsAbs(outputPath) {
		return errors.New("admission fixture requires absolute source, candidate and new output paths")
	}
	binary, err := os.Open(binaryPath)
	if err != nil {
		return err
	}
	digest := sha256.New()
	_, err = io.Copy(digest, binary)
	closeErr := binary.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	candidateSHA := hex.EncodeToString(digest.Sum(nil))
	installer, err := os.ReadFile(filepath.Join(sourceRoot, "ops/upgrade/billing-account-admission-writer-epoch-install-v1.sql"))
	if err != nil {
		return err
	}
	const functionStart = "CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch("
	_, body, found := strings.Cut(string(installer), functionStart)
	if !found {
		return errors.New("admission fixture requires the reviewed epoch function")
	}
	body, _, found = strings.Cut(body, "$epochbody$;")
	if !found || strings.Count(body, "$epochbody$") != 1 {
		return errors.New("admission fixture epoch function is ambiguous")
	}
	functionSQL := functionStart + body + "$epochbody$;"
	output, err := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		_ = output.Close()
		if resultErr != nil {
			_ = os.Remove(outputPath)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var systemID string
	var databaseOID, runtimeOID, controlOID, retiredOID int64
	var relationCount int64
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, statement := range []string{
			"SET LOCAL search_path = public",
			"SET LOCAL lock_timeout = '2s'",
			"SET LOCAL statement_timeout = '45s'",
			"SET LOCAL idle_in_transaction_session_timeout = '5s'",
			"SET LOCAL transaction_timeout = '55s'",
		} {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		var allowed bool
		if err := tx.Raw(`SELECT coalesce(
 current_database()='coreupgrade' AND current_user='qa' AND session_user=current_user
 AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port()=56561
 AND current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
 AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
 AND current_setting('synchronous_commit')='on' AND current_setting('max_prepared_transactions')='0'
 AND d.datdba=legacy.oid AND legacy.rolcanlogin
 AND NOT (legacy.rolsuper OR legacy.rolcreatedb OR legacy.rolcreaterole OR legacy.rolbypassrls OR legacy.rolreplication)
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.member=legacy.oid OR m.roleid=legacy.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_database other WHERE other.datdba=legacy.oid AND other.oid<>d.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity a WHERE a.pid<>pg_backend_pid() AND (a.datid=d.oid OR a.usesysid=legacy.oid))
 AND NOT EXISTS(SELECT 1 FROM pg_prepared_xacts)
 AND NOT EXISTS(SELECT 1 FROM pg_event_trigger)
 AND NOT EXISTS(SELECT 1 FROM pg_foreign_server)
 AND NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname IN ('newapi_core_runtime','newapi_core_data_owner','newapi_core_policy_owner','newapi_core_control_owner'))
 AND NOT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname='newapi_account_admission_control_v1')
 AND to_regclass('public.billing_account_admission_policies') IS NULL
 AND to_regclass('public.idx_billing_finalizations_admission_open_user_req') IS NULL
 AND 6=(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  WHERE n.nspname='public' AND c.relname IN ('users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations','core_im21_schema_receipts')
  AND c.relowner=legacy.oid AND c.relkind='r' AND c.relpersistence='p'
  AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity),false)
FROM pg_database d JOIN pg_roles legacy ON legacy.rolname='newapi_legacy_runtime'
WHERE d.datname=current_database()`).Row().Scan(&allowed); err != nil || !allowed {
			return errors.New("admission fixture identity, durability, real legacy ownership or offline state does not match")
		}
		if err := tx.Raw(`SELECT
 (SELECT count(*) FROM public.users WHERE (id=5301 AND username='coreqa_hot') OR (id=5302 AND username='coreqa_control'))=2
 AND NOT EXISTS(SELECT 1 FROM public.users WHERE id NOT IN (1,5301,5302))
 AND (SELECT count(*) FROM public.tokens)=2
 AND (SELECT count(*) FROM public.tokens WHERE (id=5401 AND user_id=5301) OR (id=5402 AND user_id=5302))=2
 AND (SELECT count(*) FROM public.channels)=1
 AND EXISTS(SELECT 1 FROM public.channels WHERE id=5501 AND type=1 AND base_url='http://127.0.0.1:56564' AND key='synthetic-mock-no-provider')
 AND NOT EXISTS(SELECT 1 FROM public.billing_finalizations)
 AND NOT EXISTS(SELECT 1 FROM public.balance_ledger)
 AND NOT EXISTS(SELECT 1 FROM public.balance_ledger_operations)
 AND EXISTS(SELECT 1 FROM public.core_im21_schema_receipts WHERE role='primary' AND binary_sha256=?)`, candidateSHA).Row().Scan(&allowed); err != nil || !allowed {
			return errors.New("admission fixture must contain only the seeded accounts and this candidate's completed migration")
		}
		if err := tx.Raw(`SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'`).Row().Scan(&relationCount); err != nil {
			return err
		}
		// The function keeps its reviewed bounded catalog scan. No public object
		// is hidden, renamed or skipped to satisfy that guard.
		for _, statement := range []string{
			"CREATE ROLE newapi_core_data_owner NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION",
			"CREATE ROLE newapi_core_policy_owner NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION",
			"CREATE ROLE newapi_core_control_owner NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION",
			"CREATE ROLE newapi_core_runtime LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION",
			"ALTER ROLE newapi_core_runtime SET search_path = public",
			"ALTER ROLE newapi_legacy_runtime NOLOGIN",
			"REASSIGN OWNED BY newapi_legacy_runtime TO newapi_core_data_owner",
			"REVOKE ALL ON DATABASE coreupgrade FROM PUBLIC, newapi_legacy_runtime",
			"REVOKE ALL ON SCHEMA public FROM PUBLIC, newapi_legacy_runtime",
			"REVOKE ALL ON ALL TABLES IN SCHEMA public FROM PUBLIC, newapi_legacy_runtime",
			"REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC, newapi_legacy_runtime",
			"REVOKE ALL ON ALL FUNCTIONS IN SCHEMA public FROM PUBLIC, newapi_legacy_runtime",
			"GRANT CONNECT ON DATABASE coreupgrade TO newapi_core_runtime",
			"GRANT USAGE ON SCHEMA public TO newapi_core_runtime, newapi_core_policy_owner",
			"GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO newapi_core_runtime",
			"GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO newapi_core_runtime",
			// The runtime may read schema receipts, never manufacture one.
			"REVOKE INSERT,UPDATE,DELETE ON public.core_im21_schema_receipts FROM newapi_core_runtime",
			`CREATE TABLE public.billing_account_admission_policies (
 user_id bigint PRIMARY KEY CHECK(user_id>0),enabled boolean NOT NULL DEFAULT false,
 max_pending integer NOT NULL CHECK(max_pending BETWEEN 1 AND 4096),
 max_reserved_quota bigint NOT NULL CHECK(max_reserved_quota BETWEEN 1 AND 2147483647),
 revision bigint NOT NULL CHECK(revision>0))`,
			"ALTER TABLE public.billing_account_admission_policies OWNER TO newapi_core_policy_owner",
			"REVOKE ALL ON public.billing_account_admission_policies FROM PUBLIC, newapi_core_runtime",
			"GRANT SELECT ON public.billing_account_admission_policies TO newapi_core_runtime",
			`CREATE INDEX idx_billing_finalizations_admission_open_user_req ON public.billing_finalizations(user_id,request_id)
 INCLUDE(source,state,pre_consumed,source_held) WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'`,
			"CREATE SCHEMA newapi_account_admission_control_v1 AUTHORIZATION newapi_core_control_owner",
			"REVOKE ALL ON SCHEMA newapi_account_admission_control_v1 FROM PUBLIC",
			"GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO newapi_core_runtime",
			// This new QA-only epoch is created qualified. An existing closed
			// installer and its seal are never altered by this helper.
			`CREATE TABLE newapi_account_admission_control_v1.writer_epoch (
 singleton boolean PRIMARY KEY CHECK(singleton),phase text NOT NULL CHECK(phase='qualified'),
 generation bigint NOT NULL CHECK(generation>0),login_oid oid NOT NULL CHECK(login_oid<>0::oid),
 candidate_sha256 text NOT NULL CHECK(candidate_sha256 ~ '^[0-9a-f]{64}$'),retired_login_ids text NOT NULL)`,
			"ALTER TABLE newapi_account_admission_control_v1.writer_epoch OWNER TO newapi_core_control_owner",
			"REVOKE ALL ON newapi_account_admission_control_v1.writer_epoch FROM PUBLIC, newapi_core_runtime",
			"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO newapi_core_control_owner",
			functionSQL,
			"ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) OWNER TO newapi_core_control_owner",
			"REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC",
			"GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO newapi_core_runtime",
		} {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		if err := tx.Raw(`SELECT c.system_identifier::text,d.oid::bigint,r.oid::bigint,o.oid::bigint,l.oid::bigint
FROM pg_control_system() c CROSS JOIN pg_database d CROSS JOIN pg_roles r CROSS JOIN pg_roles o CROSS JOIN pg_roles l
WHERE d.datname=current_database() AND r.rolname='newapi_core_runtime' AND o.rolname='newapi_core_control_owner' AND l.rolname='newapi_legacy_runtime'`).Row().Scan(&systemID, &databaseOID, &runtimeOID, &controlOID, &retiredOID); err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO newapi_account_admission_control_v1.writer_epoch VALUES(true,'qualified',1,?,?,?)`, runtimeOID, candidateSHA, fmt.Sprintf("[%d]", retiredOID)).Error; err != nil {
			return err
		}
		// A 768-position hot cap covers the campaign's 600 long streams plus
		// short requests; both quota caps remain finite and below MaxQuota.
		if err := tx.Exec(`INSERT INTO public.billing_account_admission_policies VALUES
 (5301,true,768,100000000,1),(5302,true,64,10000000,1)`).Error; err != nil {
			return err
		}
		var users []model.User
		if err := tx.Where("id IN ?", []int{5301, 5302}).Find(&users).Error; err != nil || len(users) != 2 {
			return errors.New("admission fixture synthetic user settings unavailable")
		}
		for _, user := range users {
			var settings dto.UserSetting
			if user.Setting != "" {
				if err := common.UnmarshalJsonStr(user.Setting, &settings); err != nil {
					return errors.New("admission fixture refuses malformed original user settings")
				}
			}
			settings.BillingPreference = "wallet_only"
			raw, err := common.Marshal(settings)
			if err != nil {
				return err
			}
			if err := tx.Model(&model.User{}).Where("id = ?", user.Id).Update("setting", string(raw)).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Read back through the actual runtime LOGIN. SET ROLE would not prove the
	// session-user fence or the absence of inherited bootstrap privileges.
	runtime, err := sql.Open("pgx", coreAdmissionRuntimeDSN)
	if err != nil {
		return err
	}
	defer runtime.Close()
	runtime.SetMaxOpenConns(1)
	var readSystem string
	var readDB, readLogin, readGeneration int64
	err = runtime.QueryRowContext(ctx, `SELECT system_identifier,database_oid::bigint,login_oid::bigint,generation
FROM newapi_account_admission_control_v1.require_writer_epoch(1,$1,$2)`, candidateSHA, fmt.Sprintf("[%d]", retiredOID)).Scan(&readSystem, &readDB, &readLogin, &readGeneration)
	if err != nil || readSystem != systemID || readDB != databaseOID || readLogin != runtimeOID || readGeneration != 1 {
		return fmt.Errorf("admission fixture runtime epoch readback failed (public objects before admission=%d): %w", relationCount, err)
	}
	var restricted bool
	err = runtime.QueryRowContext(ctx, `SELECT current_user=session_user AND current_user='newapi_core_runtime'
 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT has_database_privilege(r.oid,current_database(),'CREATE,TEMPORARY')
 AND NOT has_schema_privilege(r.oid,'public','CREATE')
 AND NOT EXISTS(SELECT 1 FROM pg_class c WHERE c.relowner=r.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.member=r.oid OR m.roleid=r.oid)
 AND has_table_privilege(r.oid,'public.billing_account_admission_policies','SELECT')
 AND NOT has_table_privilege(r.oid,'public.billing_account_admission_policies','INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT has_any_column_privilege(r.oid,'public.billing_account_admission_policies','INSERT,UPDATE,REFERENCES')
 AND NOT has_table_privilege(r.oid,'newapi_account_admission_control_v1.writer_epoch','SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT has_table_privilege(r.oid,'public.core_im21_schema_receipts','INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 FROM pg_roles r WHERE r.rolname=session_user`).Scan(&restricted)
	if err != nil || !restricted {
		return errors.New("admission fixture runtime privileges did not remain restricted")
	}
	legacy, err := sql.Open("pgx", "postgres://newapi_legacy_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable")
	if err != nil {
		return err
	}
	legacyErr := legacy.PingContext(ctx)
	_ = legacy.Close()
	var denied *pgconn.PgError
	if !errors.As(legacyErr, &denied) || denied.Code != "28000" {
		return errors.New("admission fixture real retired login was not rejected by PostgreSQL")
	}
	config, err := common.Marshal(map[string]any{
		"version": "ordinary-wallet-v1", "system_identifier": systemID,
		"database_oid": databaseOID, "login_oid": runtimeOID, "owner_oid": controlOID,
		"generation": 1, "candidate_sha256": candidateSHA, "retired_login_oids": []int64{retiredOID},
		"allowed_upstream_origins": []string{"http://127.0.0.1:56564"},
	})
	if err != nil {
		return err
	}
	if _, err := output.Write(config); err != nil {
		return err
	}
	if err := output.Sync(); err != nil {
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	fmt.Printf("Installed isolated bounded account admission; public objects before admission=%d; retired actual legacy login; runtime=%s\n", relationCount, "newapi_core_runtime")
	return nil
}
