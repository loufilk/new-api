package model

import (
	"context"
	"database/sql"
	"encoding/hex"

	"gorm.io/gorm"
)

// Both authorities enter the same financial primitives. The original fixture
// predicate is intentionally unchanged and can never construct a live runtime.
func requireBillingLaneV1AuthorityTx(tx *gorm.DB, cap billingLaneV1LabCapability) error {
	if cap.runtime == nil {
		return requireBillingLaneV1OwnerFixtureTx(tx, cap)
	}
	if cap.isolatedFixture || !cap.runtime.valid() {
		return ErrFundedLaneV1Unavailable
	}
	return cap.runtime.lockAuthority(tx)
}

const fundedLaneV1RuntimeGuardBody = `
DECLARE i newapi_funded_lane_control_v1.installation%ROWTYPE; actual_login oid; actual_db oid;
BEGIN
 SELECT oid INTO STRICT actual_login FROM pg_catalog.pg_roles WHERE rolname=session_user;
 SELECT oid INTO STRICT actual_db FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database();
 SELECT * INTO STRICT i FROM newapi_funded_lane_control_v1.installation WHERE singleton FOR SHARE;
 IF i.version IS DISTINCT FROM 'funded-lane-v1' OR i.phase IS DISTINCT FROM 'active'
    OR i.generation IS DISTINCT FROM p_generation OR i.candidate_sha256 IS DISTINCT FROM p_candidate
    OR i.login_oid IS DISTINCT FROM actual_login OR i.database_oid IS DISTINCT FROM actual_db
    OR i.system_identifier IS DISTINCT FROM (SELECT system_identifier::text FROM pg_catalog.pg_control_system())
    OR pg_catalog.current_setting('transaction_isolation')<>'read committed'
    OR pg_catalog.current_setting('transaction_read_only')<>'off' OR pg_catalog.pg_is_in_recovery() THEN
  RAISE EXCEPTION 'funded lane runtime authority denied' USING ERRCODE='42501';
 END IF;
 RETURN true;
END
`

// The extra pools are bound separately to the same observed database, login,
// epoch and binary. No ordinary-main-pool condition is weakened or bypassed.
func (r *FundedLaneRuntimeV1) lockAuthority(tx *gorm.DB) error {
	if !r.valid() || !ordinaryBillingAdmissionStandardPostgres(tx) || tx.Config.ConnPool != r.pool ||
		tx.Statement.Context == nil || tx.Statement.Context.Err() != nil {
		return ErrFundedLaneV1Unavailable
	}
	native, ok := tx.Statement.ConnPool.(*sql.Tx)
	if !ok || native == nil {
		return ErrFundedLaneV1Unavailable
	}
	ctx := tx.Statement.Context
	// Keep the session check separate: the catalog statements are only planned
	// after the original search path, relation identities and isolation pass.
	if !billingAdmissionObservedPredicate(native.QueryRowContext(ctx, ordinaryBillingAdmissionSessionSQL)) {
		return ErrFundedLaneV1Unavailable
	}
	roster, ok := r.epoch.canonicalRoster()
	if !ok {
		return ErrFundedLaneV1Unavailable
	}
	var epochCatalog, runtimeCatalog bool
	if err := native.QueryRowContext(ctx, fundedLaneV1CombinedCatalogSQL,
		r.epoch.loginOID, r.epoch.ownerOID, r.epoch.databaseOID,
		billingAdmissionWriterEpochGuardBody, fundedLaneV1RuntimeGuardBody).Scan(&epochCatalog, &runtimeCatalog); err != nil ||
		!epochCatalog || !runtimeCatalog {
		return ErrFundedLaneV1Unavailable
	}
	// Neither definer call may even be planned until both complete catalogs are
	// acknowledged. CASE alone cannot fence IMMUTABLE evaluation by the planner.
	if !billingAdmissionObservedPredicate(native.QueryRowContext(ctx, fundedLaneV1AuthorityGuardSQL,
		r.epoch.generation, hex.EncodeToString(r.epoch.candidate[:]), roster,
		r.epoch.systemID, r.epoch.databaseOID, r.epoch.loginOID)) || !r.valid() {
		return ErrFundedLaneV1Unavailable
	}
	return nil
}

// Both are pure catalog reads. The original epoch predicate remains shared with
// ordinary admission; parameters 1..4 retain its original meaning.
const fundedLaneV1CombinedCatalogSQL = `SELECT (` + billingAdmissionWriterEpochCatalogSQL + `) IS TRUE,
 (` + fundedLaneV1AuthorityCatalogSQL + `) IS TRUE`

const fundedLaneV1AuthorityCatalogSQL = `SELECT
 n.nspowner=$2::pg_catalog.oid AND c.relowner=$2::pg_catalog.oid AND p.proowner=$2::pg_catalog.oid AND p.prosecdef AND p.provolatile='v'
 AND p.prokind='f' AND NOT p.proretset AND p.prorettype='pg_catalog.bool'::pg_catalog.regtype
 AND p.proparallel='u' AND p.prosupport::pg_catalog.oid=0::pg_catalog.oid AND lang.lanname='plpgsql'
 AND p.prosrc=$5 AND p.proconfig=ARRAY['search_path=pg_catalog','row_security=off']::text[]
 AND c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND NOT pg_catalog.has_schema_privilege($1::oid,n.oid,'CREATE')
 AND NOT pg_catalog.has_table_privilege($1::oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
 AND NOT pg_catalog.has_any_column_privilege($1::oid,c.oid,'INSERT,UPDATE,REFERENCES')
 AND pg_catalog.has_function_privilege($1::oid,p.oid,'EXECUTE')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a WHERE a.grantee=0 AND a.privilege_type='EXECUTE')
 FROM pg_catalog.pg_namespace n JOIN pg_catalog.pg_class c ON c.relnamespace=n.oid AND c.relname='installation'
 JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure('newapi_funded_lane_control_v1.require_runtime(pg_catalog.int8,pg_catalog.text)')::pg_catalog.oid
  AND p.pronamespace=n.oid AND p.proname='require_runtime' AND p.pronargs=2
 JOIN pg_catalog.pg_language lang ON lang.oid=p.prolang
 WHERE n.nspname='newapi_funded_lane_control_v1'`

// MATERIALIZED evaluates the qualified writer guard once. The scalar subquery
// requires exactly one matching identity before the runtime guard can execute;
// false, null, missing or multiple identities cannot grant authority. Both
// original FOR SHARE locks remain held by the surrounding native transaction.
const fundedLaneV1AuthorityGuardSQL = `WITH writer_identity AS MATERIALIZED (
 SELECT system_identifier,database_oid::pg_catalog.int8 AS database_oid,
  login_oid::pg_catalog.int8 AS login_oid,generation
 FROM newapi_account_admission_control_v1.require_writer_epoch($1::pg_catalog.int8,$2::pg_catalog.text,$3::pg_catalog.text)
)
SELECT CASE WHEN (SELECT system_identifier OPERATOR(pg_catalog.=) $4::pg_catalog.text
 AND database_oid OPERATOR(pg_catalog.=) $5::pg_catalog.int8
 AND login_oid OPERATOR(pg_catalog.=) $6::pg_catalog.int8
 AND generation OPERATOR(pg_catalog.=) $1::pg_catalog.int8 FROM writer_identity) IS TRUE
 THEN newapi_funded_lane_control_v1.require_runtime($1::pg_catalog.int8,$2::pg_catalog.text)
 ELSE false END`

func verifyFundedLaneV1InstallationTx(tx *gorm.DB, r *FundedLaneRuntimeV1) error {
	var valid bool
	err := tx.Raw(`SELECT
 (SELECT count(*) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname=ANY(ARRAY['billing_lane_grants_v1','billing_lane_controls_v1','billing_lane_transfers_v1','billing_lane_returns_v1','billing_lane_usage_evidence_v1','billing_lane_settlement_events_v1','billing_lane_cancellation_events_v1','billing_lane_used_returns_v1','billing_lane_projection_pending_v1','billing_lane_projection_sweep_v1','billing_lane_projection_applied_v1','billing_lane_projection_totals_v1','billing_lane_log_pending_v1'])
 AND c.relkind='r' AND c.relpersistence='p' AND c.relowner=? AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND NOT pg_catalog.has_table_privilege(session_user,c.oid,'TRUNCATE,TRIGGER')
 AND NOT EXISTS(SELECT 1 FROM pg_catalog.pg_inherits x WHERE x.inhrelid=c.oid OR x.inhparent=c.oid))=13
 AND NOT EXISTS(SELECT 1 FROM pg_catalog.pg_class t JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname='public' AND t.relname IN('users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations','options','channels') AND (t.relowner=(SELECT oid FROM pg_catalog.pg_roles WHERE rolname=session_user) OR pg_catalog.has_table_privilege(session_user,t.oid,'TRUNCATE,TRIGGER,REFERENCES,MAINTAIN') OR pg_catalog.has_any_column_privilege(session_user,t.oid,'REFERENCES')))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint c JOIN pg_catalog.pg_class t ON t.oid=c.conrelid JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname='public' AND c.conname IN ('billing_lane_grants_v1_sealed','billing_finalizations_lane_v1_sealed','billing_lane_controls_v1_sealed','billing_lane_transfers_v1_sealed'))
 AND (SELECT count(*) FROM pg_catalog.pg_trigger t WHERE t.tgname=ANY(ARRAY['funded_lane_runtime_user_scope_v1','funded_lane_runtime_token_scope_v1','funded_lane_runtime_owner_scope_v1','funded_lane_runtime_grant_cap_v1']) AND NOT t.tgisinternal AND t.tgenabled IN ('O','A'))=4
 AND EXISTS(SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid='public.options'::regclass AND t.tgname='funded_lane_runtime_group_policy_v1' AND t.tgtype=31 AND t.tgqual IS NULL AND NOT t.tgisinternal AND t.tgenabled IN('O','A'))
 AND EXISTS (SELECT 1 FROM pg_catalog.pg_attribute WHERE attrelid='public.billing_lane_grants_v1'::regclass AND attname='max_pending' AND attnotnull AND NOT attisdropped)
 AND EXISTS (SELECT 1 FROM pg_catalog.pg_attribute WHERE attrelid='public.billing_lane_grants_v1'::regclass AND attname='max_reserved_quota' AND attnotnull AND NOT attisdropped)
 AND (SELECT count(*) FROM pg_catalog.pg_attribute a WHERE a.attrelid='public.billing_lane_log_pending_v1'::regclass AND a.attnum>0 AND NOT a.attisdropped AND a.attnotnull
  AND ((a.attname IN('request_id','last_error_code') AND a.atttypid='pg_catalog.varchar'::regtype AND a.atttypmod=68)
   OR (a.attname IN('next_retry_at','created_at','updated_at') AND a.atttypid='pg_catalog.int8'::regtype)
   OR (a.attname='attempts' AND a.atttypid='pg_catalog.int4'::regtype)))=6
 AND EXISTS(SELECT 1 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_attribute a ON a.attrelid=i.indrelid AND a.attname='next_retry_at'
  JOIN pg_catalog.pg_attribute b ON b.attrelid=i.indrelid AND b.attname='request_id'
  WHERE i.indrelid='public.billing_lane_log_pending_v1'::regclass AND i.indisvalid AND i.indisready AND i.indislive AND i.indnkeyatts=2 AND i.indkey[0]=a.attnum AND i.indkey[1]=b.attnum AND pg_catalog.pg_get_expr(i.indpred,i.indrelid)='(next_retry_at > 0)')
 AND EXISTS(SELECT 1 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_attribute a ON a.attrelid=i.indrelid AND a.attname='request_id'
  WHERE i.indrelid='public.billing_lane_log_pending_v1'::regclass AND i.indisprimary AND i.indisvalid AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum)
 AND EXISTS(SELECT 1 FROM pg_catalog.pg_constraint c WHERE c.conrelid='public.billing_lane_log_pending_v1'::regclass AND c.contype='f' AND c.convalidated AND c.confrelid='public.billing_finalizations'::regclass)
`, r.epoch.ownerOID).Scan(&valid).Error
	if err != nil || !valid {
		return ErrFundedLaneV1Unavailable
	}
	return nil
}

type FundedLaneV1Enrollment struct {
	UserID           int
	Enabled          bool
	PolicyRevision   int64
	MaxPending       int
	MaxReservedQuota int
}

func (r *FundedLaneRuntimeV1) Enrollment(ctx context.Context, userID int) (FundedLaneV1Enrollment, error) {
	if userID < 1 {
		return FundedLaneV1Enrollment{}, errBillingLaneV1Owner
	}
	var enrollment FundedLaneV1Enrollment
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		result := tx.Raw(`SELECT a.user_id,a.enabled,a.policy_revision,a.max_pending,a.max_reserved_quota
 FROM newapi_funded_lane_control_v1.accounts a JOIN public.billing_account_admission_policies p ON p.user_id=a.user_id
 WHERE a.user_id=? AND p.enabled AND p.revision=a.policy_revision AND p.max_pending=a.max_pending AND p.max_reserved_quota=a.max_reserved_quota`, userID).Scan(&enrollment)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrFundedLaneV1Unavailable
		}
		return nil
	})
	if err != nil {
		return FundedLaneV1Enrollment{}, err
	}
	return enrollment, nil
}

type FundedLaneV1PoolStats struct {
	Requests    sql.DBStats
	Maintenance sql.DBStats
}

func (r *FundedLaneRuntimeV1) PoolStats() FundedLaneV1PoolStats {
	if !r.valid() {
		return FundedLaneV1PoolStats{}
	}
	stats := FundedLaneV1PoolStats{Requests: r.pool.Stats()}
	if r.maintenance != nil {
		stats.Maintenance = r.maintenance.pool.Stats()
	}
	return stats
}

// ConfigureMaintenancePool is called before workers/ingress start. This pool
// is independently read back under the same identity and has no ability to
// manufacture new dispatch attempts from recovered request owners.
func (r *FundedLaneRuntimeV1) ConfigureMaintenancePool(ctx context.Context, db *gorm.DB) error {
	if !r.valid() || r.maintenance != nil {
		return ErrFundedLaneV1Unavailable
	}
	pool := ordinaryBillingAdmissionMainPool(db)
	if pool == nil || pool == r.pool || pool == ordinaryBillingAdmissionMainPool(DB) {
		return ErrFundedLaneV1Unavailable
	}
	m := &FundedLaneRuntimeV1{main: db, pool: pool, epoch: r.epoch, anchor: r.anchor, isMaintenance: true}
	m.store = &PaidLaneV1Store{db: db, cap: billingLaneV1LabCapability{runtime: m}}
	if err := m.transaction(ctx, func(tx *gorm.DB) error { return verifyFundedLaneV1InstallationTx(tx, m) }); err != nil {
		return err
	}
	r.maintenance = m
	return nil
}

func (r *FundedLaneRuntimeV1) maintenanceRuntime() *FundedLaneRuntimeV1 {
	if r == nil {
		return nil
	}
	if r.isMaintenance {
		return r
	}
	return r.maintenance
}
