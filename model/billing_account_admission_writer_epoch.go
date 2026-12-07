package model

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"

	"gorm.io/gorm"
)

// The startup reader binds this private expectation to an independently
// installed epoch. HTTP and cached enrollment cannot issue it. The control
// owner pins the candidate digest and complete retired-login roster.
type billingAdmissionWriterEpochExpectation struct {
	systemID                        string
	databaseOID, loginOID, ownerOID int64
	generation                      int64
	candidate                       [sha256.Size]byte
	retiredOID                      []int64
}

const billingAdmissionMaxRetiredRoles = 16

func (e billingAdmissionWriterEpochExpectation) canonicalRoster() (string, bool) {
	systemID, err := strconv.ParseUint(e.systemID, 10, 64)
	if err != nil || systemID == 0 || strconv.FormatUint(systemID, 10) != e.systemID ||
		e.databaseOID <= 0 || e.databaseOID > math.MaxUint32 || e.loginOID <= 0 || e.loginOID > math.MaxUint32 ||
		e.ownerOID <= 0 || e.ownerOID > math.MaxUint32 || e.ownerOID == e.loginOID ||
		e.generation <= 0 || e.candidate == [sha256.Size]byte{} ||
		len(e.retiredOID) == 0 || len(e.retiredOID) > billingAdmissionMaxRetiredRoles {
		return "", false
	}
	var previous int64
	for _, oid := range e.retiredOID {
		if oid <= previous || oid > math.MaxUint32 || oid == e.loginOID || oid == e.ownerOID {
			return "", false
		}
		previous = oid
	}
	b, err := json.Marshal(e.retiredOID)
	return string(b), err == nil
}

// The reviewed installer uses this exact function body. It runs as a
// non-login control owner with a fixed pg_catalog/pg_temp search path. Runtime
// gets EXECUTE only and can neither lock the epoch table directly nor change it.
// Replace the epoch only under FOR UPDATE while ingress remains closed; this
// FOR SHARE is in the original native billing transaction, not a startup latch.
// Bind the complete namespace join and public relation scope inside CASE before
// evaluating privileges. This keeps native permission checks inside that scope
// without a materialized relation set. PostgreSQL still makes every decision.
const billingAdmissionWriterEpochGuardBody = `
DECLARE
  g newapi_account_admission_control_v1.writer_epoch%ROWTYPE;
  actual_login pg_catalog.oid;
  actual_db pg_catalog.oid;
BEGIN
  SELECT oid INTO STRICT actual_login FROM pg_catalog.pg_roles WHERE rolname=session_user;
  SELECT d.oid INTO STRICT actual_db FROM pg_catalog.pg_database d WHERE d.datname=pg_catalog.current_database();
  IF p_generation IS NULL OR p_generation <= 0 OR p_candidate IS NULL
     OR p_candidate !~ '^[a-f0-9]{64}$' OR p_retired IS NULL
     OR pg_catalog.octet_length(p_retired) NOT BETWEEN 3 AND 192 THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  SELECT * INTO STRICT g FROM newapi_account_admission_control_v1.writer_epoch WHERE singleton FOR SHARE;
  IF g.phase IS DISTINCT FROM 'qualified' OR g.generation IS DISTINCT FROM p_generation
     OR g.candidate_sha256 IS DISTINCT FROM p_candidate OR g.retired_login_ids IS DISTINCT FROM p_retired
     OR g.login_oid IS DISTINCT FROM actual_login OR pg_catalog.pg_is_in_recovery()
     OR pg_catalog.current_setting('max_prepared_transactions') <> '0'
     OR EXISTS (SELECT 1 FROM pg_catalog.pg_prepared_xacts p WHERE p.database=pg_catalog.current_database())
     OR (SELECT pg_catalog.count(*) FROM (SELECT 1 FROM pg_catalog.pg_class c
         JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' LIMIT 4097) scope) > 4096 THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  IF EXISTS (
    SELECT 1 FROM pg_catalog.jsonb_array_elements_text(p_retired::pg_catalog.jsonb) x(v)
    LEFT JOIN pg_catalog.pg_roles r ON r.oid::pg_catalog.int8=x.v::pg_catalog.int8
    WHERE r.oid IS NULL OR r.oid=actual_login OR r.rolname=current_user
       OR r.rolcanlogin OR r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls
       OR pg_catalog.has_database_privilege(r.oid,actual_db,'CONNECT,CREATE,TEMPORARY')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=r.oid OR m.roleid=r.oid)
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity a WHERE a.usesysid=r.oid)
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_namespace n
                  WHERE n.nspname IN ('public','newapi_account_admission_control_v1')
                  AND pg_catalog.has_schema_privilege(r.oid,n.oid,'CREATE'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
                  WHERE n.nspname='public' AND c.relkind IN ('r','p','v','m','f')
                    AND CASE WHEN c.relnamespace=n.oid AND n.nspname='public' AND c.relkind IN ('r','p','v','m','f') THEN (c.relowner=r.oid OR
                         pg_catalog.has_table_privilege(r.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN') OR
                         pg_catalog.has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE,REFERENCES')) ELSE false END)
  ) THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  RETURN QUERY SELECT c.system_identifier::pg_catalog.text, actual_db, actual_login, g.generation
  FROM pg_catalog.pg_control_system() c;
END
`

// Nothing here searches for an alternative function, role, schema, or session.
// Compare exact catalog shape and source before invoking any definer routine.
// Every resolvable name/operator and cast belongs to pg_catalog, including
// membership comparisons: this predicate can be planned before the caller's
// search path has been acknowledged. COALESCE and boolean tests are SQL syntax.
const billingAdmissionWriterEpochCatalogSQL = `SELECT
 a.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) $1::pg_catalog.int8
 AND o.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) $2::pg_catalog.int8
 AND d.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) $3::pg_catalog.int8
 AND current_user OPERATOR(pg_catalog.=) session_user
 AND a.oid OPERATOR(pg_catalog.<>) o.oid
 AND d.datdba OPERATOR(pg_catalog.<>) a.oid AND d.datdba OPERATOR(pg_catalog.<>) o.oid
 AND a.rolcanlogin AND NOT (a.rolsuper OR a.rolcreaterole OR a.rolcreatedb OR a.rolbypassrls OR a.rolreplication)
 AND NOT (o.rolcanlogin OR o.rolsuper OR o.rolcreaterole OR o.rolcreatedb OR o.rolbypassrls OR o.rolreplication)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
  WHERE m.member OPERATOR(pg_catalog.=) ANY (ARRAY[a.oid,o.oid]::pg_catalog.oid[])
   OR m.roleid OPERATOR(pg_catalog.=) ANY (ARRAY[a.oid,o.oid]::pg_catalog.oid[]))
 AND pg_catalog.has_schema_privilege(a.oid,n.oid,'USAGE'::pg_catalog.text)
 AND NOT pg_catalog.has_schema_privilege(a.oid,n.oid,'CREATE'::pg_catalog.text)
 AND NOT pg_catalog.has_schema_privilege(a.oid,'public'::pg_catalog.text,'CREATE'::pg_catalog.text)
 AND NOT pg_catalog.has_database_privilege(a.oid,d.oid,'CREATE,TEMPORARY'::pg_catalog.text)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(n.nspacl,pg_catalog.acldefault('n'::pg_catalog."char",n.nspowner))) x
  WHERE x.grantee OPERATOR(pg_catalog.<>) ALL (ARRAY[a.oid,o.oid]::pg_catalog.oid[])
   OR (x.grantee OPERATOR(pg_catalog.=) a.oid AND x.is_grantable))
 AND p.proowner OPERATOR(pg_catalog.=) o.oid AND p.prosecdef AND p.proretset
 AND p.prokind OPERATOR(pg_catalog.=) 'f'::pg_catalog."char"
 AND p.provolatile OPERATOR(pg_catalog.=) 'v'::pg_catalog."char"
 AND p.proparallel OPERATOR(pg_catalog.=) 'u'::pg_catalog."char"
 AND p.prosupport::pg_catalog.oid OPERATOR(pg_catalog.=) 0::pg_catalog.oid
 AND lang.lanname OPERATOR(pg_catalog.=) 'plpgsql'::pg_catalog.name
 AND p.proconfig OPERATOR(pg_catalog.=) ARRAY['search_path=pg_catalog, pg_temp'::pg_catalog.text]::pg_catalog.text[]
 AND p.prosrc OPERATOR(pg_catalog.=) $4::pg_catalog.text
 AND pg_catalog.has_function_privilege(a.oid,p.oid,'EXECUTE'::pg_catalog.text)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(p.proacl,pg_catalog.acldefault('f'::pg_catalog."char",p.proowner))) x
  WHERE x.grantee OPERATOR(pg_catalog.<>) ALL (ARRAY[a.oid,o.oid]::pg_catalog.oid[])
   OR (x.grantee OPERATOR(pg_catalog.=) a.oid AND x.is_grantable))
 AND c.relowner OPERATOR(pg_catalog.=) o.oid
 AND c.relkind OPERATOR(pg_catalog.=) 'r'::pg_catalog."char"
 AND c.relpersistence OPERATOR(pg_catalog.=) 'p'::pg_catalog."char" AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND NOT pg_catalog.has_table_privilege(a.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN'::pg_catalog.text)
 AND NOT pg_catalog.has_any_column_privilege(a.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES'::pg_catalog.text)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(c.relacl,pg_catalog.acldefault('r'::pg_catalog."char",c.relowner))) x
  WHERE x.grantee OPERATOR(pg_catalog.<>) o.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute col
  WHERE col.attrelid OPERATOR(pg_catalog.=) c.oid AND col.attnum OPERATOR(pg_catalog.>) 0::pg_catalog.int2 AND col.attacl IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT t.tgisinternal)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite r WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent OPERATOR(pg_catalog.=) c.oid OR i.inhrelid OPERATOR(pg_catalog.=) c.oid)
 AND pg_catalog.current_setting('server_version_num'::pg_catalog.text) OPERATOR(pg_catalog.=) '180006'::pg_catalog.text
 AND pg_catalog.current_setting('fsync'::pg_catalog.text) OPERATOR(pg_catalog.=) 'on'::pg_catalog.text
 AND pg_catalog.current_setting('full_page_writes'::pg_catalog.text) OPERATOR(pg_catalog.=) 'on'::pg_catalog.text
 AND pg_catalog.current_setting('synchronous_commit'::pg_catalog.text) OPERATOR(pg_catalog.=) 'on'::pg_catalog.text
FROM pg_catalog.pg_roles a
JOIN pg_catalog.pg_database d ON d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database()
JOIN pg_catalog.pg_namespace n ON n.nspname OPERATOR(pg_catalog.=) 'newapi_account_admission_control_v1'::pg_catalog.name
JOIN pg_catalog.pg_roles o ON o.oid OPERATOR(pg_catalog.=) n.nspowner
JOIN pg_catalog.pg_proc p ON p.oid OPERATOR(pg_catalog.=) pg_catalog.to_regprocedure(
 'newapi_account_admission_control_v1.require_writer_epoch(pg_catalog.int8,pg_catalog.text,pg_catalog.text)'::pg_catalog.text)::pg_catalog.oid
 AND p.pronamespace OPERATOR(pg_catalog.=) n.oid
JOIN pg_catalog.pg_language lang ON lang.oid OPERATOR(pg_catalog.=) p.prolang
JOIN pg_catalog.pg_class c ON c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass('newapi_account_admission_control_v1.writer_epoch'::pg_catalog.text)::pg_catalog.oid
 AND c.relnamespace OPERATOR(pg_catalog.=) n.oid
WHERE a.rolname OPERATOR(pg_catalog.=) session_user`

const billingAdmissionWriterEpochCallSQL = `SELECT system_identifier,database_oid::pg_catalog.int8,login_oid::pg_catalog.int8,generation
FROM newapi_account_admission_control_v1.require_writer_epoch($1::pg_catalog.int8,$2::pg_catalog.text,$3::pg_catalog.text)`

// This qualifies the database half of the operator's writer handoff. It cannot
// discover the full old-writer roster, prove an image is the only holder of the
// new login, or stop a detached sender. Runtime reservation/dispatch keep this
// exact lock; the offline procedure separately drains/terminates old processes.
func lockBillingAdmissionWriterEpochTx(tx, main *gorm.DB, nativeMain *sql.DB, expected billingAdmissionWriterEpochExpectation) error {
	roster, valid := expected.canonicalRoster()
	if !valid {
		return ErrBillingAccountAdmissionUnavailable
	}
	if err := qualifyOrdinaryBillingAdmissionWriterTx(tx, main, nativeMain); err != nil {
		return err
	}
	native := tx.Statement.ConnPool.(*sql.Tx)
	ctx := tx.Statement.Context
	if !billingAdmissionObservedPredicate(native.QueryRowContext(ctx, billingAdmissionWriterEpochCatalogSQL,
		expected.loginOID, expected.ownerOID, expected.databaseOID, billingAdmissionWriterEpochGuardBody)) {
		return ErrBillingAccountAdmissionUnavailable
	}
	var systemID string
	var databaseOID, loginOID, generation int64
	err := native.QueryRowContext(ctx, billingAdmissionWriterEpochCallSQL, expected.generation, hex.EncodeToString(expected.candidate[:]), roster).
		Scan(&systemID, &databaseOID, &loginOID, &generation)
	if err != nil || ctx.Err() != nil || DB != main || ordinaryBillingAdmissionMainPool(main) != nativeMain ||
		systemID != expected.systemID || databaseOID != expected.databaseOID || loginOID != expected.loginOID ||
		generation != expected.generation {
		return ErrBillingAccountAdmissionUnavailable
	}
	return nil
}
