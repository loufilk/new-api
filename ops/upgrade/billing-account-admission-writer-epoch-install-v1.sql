-- Explicitly closed operator control fixture, not an activation script.
-- Requires prior empty policy installation and independently owned fresh PG18.6.
\set ON_ERROR_STOP on
\set VERBOSITY terse
\pset pager off
\if :{?admission_fixture_id}
\else
SELECT 1/0 AS missing_admission_fixture_id;
\endif
\if :{?admission_fixture_port}
\else
SELECT 1/0 AS missing_admission_fixture_port;
\endif
\if :{?admission_system_identifier}
\else
SELECT 1/0 AS missing_admission_system_identifier;
\endif
\if :{?admission_candidate_sha256}
\else
SELECT 1/0 AS missing_admission_candidate_sha256;
\endif
\if :{?admission_retired_login_ids}
\else
SELECT 1/0 AS missing_admission_retired_login_ids;
\endif

BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL lock_timeout = '1s';
SET LOCAL statement_timeout = '15s';
SET LOCAL idle_in_transaction_session_timeout = '5s';
SET LOCAL transaction_timeout = '30s';
SELECT 'newapi_aa_runtime_'||:'admission_fixture_id' AS epoch_runtime,
       'newapi_aa_epoch_'||:'admission_fixture_id' AS epoch_owner,
       'newapi_aa_policy_'||:'admission_fixture_id' AS epoch_policy_owner
\gset

SELECT coalesce(
    :'admission_fixture_id' ~ '^[0-9a-f]{32}$'
    AND :'admission_fixture_port' ~ '^[0-9]{4,5}$'
    AND :'admission_system_identifier' ~ '^[0-9]{1,20}$'
    AND :'admission_candidate_sha256' ~ '^[0-9a-f]{64}$'
    AND :'admission_candidate_sha256'<>repeat('0',64)
    AND :'admission_retired_login_ids' ~ '^\[[1-9][0-9]{0,9}(,[1-9][0-9]{0,9}){0,15}\]$'
    AND current_database()='newapi_aa_'||:'admission_fixture_id'
    AND shobj_description(d.oid,'pg_database')='newapi-admission-isolated-v1:'||:'admission_fixture_id'
    AND session_user='newapi_aa_install_'||:'admission_fixture_id'
    AND current_user=session_user AND installer.rolcanlogin AND runtime.rolcanlogin
    AND NOT control.rolcanlogin AND NOT policy.rolcanlogin
    AND 4=(SELECT count(*) FROM pg_roles r WHERE r.oid IN (installer.oid,runtime.oid,control.oid,policy.oid)
      AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolbypassrls OR r.rolreplication))
    AND EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.roleid=policy.oid AND m.member=installer.oid
      AND m.set_option AND NOT m.inherit_option AND NOT m.admin_option)
    AND EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.roleid=control.oid AND m.member=installer.oid
      AND m.set_option AND NOT m.inherit_option AND NOT m.admin_option)
    AND 2=(SELECT count(*) FROM pg_auth_members m
      WHERE m.member IN (installer.oid,runtime.oid,control.oid,policy.oid)
         OR m.roleid IN (installer.oid,runtime.oid,control.oid,policy.oid))
    AND ns.nspowner NOT IN (runtime.oid,control.oid,policy.oid)
    AND NOT has_schema_privilege(policy.oid,ns.oid,'CREATE')
    AND has_schema_privilege(runtime.oid,ns.oid,'USAGE')
    AND NOT has_schema_privilege(runtime.oid,ns.oid,'CREATE')
    AND NOT has_schema_privilege(control.oid,ns.oid,'CREATE')
    AND has_database_privilege(runtime.oid,d.oid,'CONNECT')
    AND NOT has_database_privilege(runtime.oid,d.oid,'CREATE,TEMPORARY')
    AND NOT has_database_privilege(control.oid,d.oid,'CONNECT,CREATE,TEMPORARY')
    AND has_function_privilege(control.oid,'pg_catalog.pg_control_system()','EXECUTE')
    AND NOT has_function_privilege(runtime.oid,'pg_catalog.pg_control_system()','EXECUTE')
    AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(d.datacl,acldefault('d',d.datdba))) a WHERE a.grantee=0)
    AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(ns.nspacl,acldefault('n',ns.nspowner))) a WHERE a.grantee=0)
    AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port() BETWEEN 1024 AND 65535
    AND inet_server_port()=:'admission_fixture_port'::integer
    AND ctrl.system_identifier::text=:'admission_system_identifier'
    AND current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
    AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
    AND current_setting('synchronous_commit')='on' AND current_setting('max_prepared_transactions')='0'
    AND NOT EXISTS (SELECT 1 FROM pg_prepared_xacts p WHERE p.database=current_database())
    AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.datid=d.oid AND a.pid<>pg_backend_pid())
    AND NOT EXISTS (SELECT 1 FROM pg_event_trigger)
    AND NOT EXISTS (SELECT 1 FROM pg_foreign_server)
    AND to_regnamespace('newapi_account_admission_control_v1') IS NULL,
    false) AS epoch_scope_ok
FROM pg_database d JOIN pg_roles installer ON installer.oid=d.datdba AND installer.rolname=session_user
JOIN pg_roles runtime ON runtime.rolname=:'epoch_runtime'
JOIN pg_roles control ON control.rolname=:'epoch_owner'
JOIN pg_roles policy ON policy.rolname=:'epoch_policy_owner'
JOIN pg_namespace ns ON ns.nspname='public'
CROSS JOIN pg_control_system() ctrl
WHERE d.datname=current_database()
\gset
\if :epoch_scope_ok
\else
\echo Refused: unqualified/used fixture, incompatible identity, or control namespace already exists.
SELECT 1/0;
\endif

-- No mutation can repair an incomplete or noncanonical retired roster.
WITH roster(id, sequence) AS (
    SELECT v::bigint, position FROM jsonb_array_elements_text(:'admission_retired_login_ids'::jsonb)
      WITH ORDINALITY AS x(v,position)
), roles AS (
    SELECT roster.id, roster.sequence, r.* FROM roster LEFT JOIN pg_roles r ON r.oid::bigint=roster.id
)
SELECT '['||string_agg(id::text,',' ORDER BY id)||']'=:'admission_retired_login_ids'
 AND count(DISTINCT id)=count(*) AND count(*) BETWEEN 1 AND 16
 AND bool_and(oid IS NOT NULL AND id BETWEEN 1 AND 4294967295
  AND rolname NOT IN (:'epoch_runtime',:'epoch_owner',:'epoch_policy_owner',session_user)
  AND NOT (rolcanlogin OR rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls OR rolreplication)
  AND NOT has_database_privilege(oid,current_database(),'CONNECT,CREATE,TEMPORARY')
  AND NOT EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member=roles.oid OR m.roleid=roles.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.usesysid=roles.oid))
 AS epoch_retired_catalog_ok
FROM roles
\gset
\if :epoch_retired_catalog_ok
\else
\echo Refused: old login roster is not a strictly canonical list of positively retired identities.
SELECT 1/0;
\endif

SELECT 5=(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relkind='r' AND c.relpersistence='p' AND c.relowner=(SELECT oid FROM pg_roles WHERE rolname=session_user)
 AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND c.relname IN ('users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations'))
 AND EXISTS (SELECT 1 FROM pg_class c JOIN pg_roles p ON p.oid=c.relowner
   WHERE c.oid=to_regclass('public.billing_account_admission_policies')
   AND p.rolname='newapi_aa_policy_'||:'admission_fixture_id' AND NOT p.rolcanlogin
   AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity AND c.relkind='r' AND c.relpersistence='p')
 AS epoch_base_ok
\gset
\if :epoch_base_ok
\else
\echo Refused: exact isolated base and empty-policy installer prerequisite missing.
SELECT 1/0;
\endif

LOCK TABLE public.users,public.tokens,public.billing_finalizations,public.balance_ledger,
 public.balance_ledger_operations IN SHARE MODE;
SELECT NOT EXISTS (SELECT 1 FROM public.users)
 AND NOT EXISTS (SELECT 1 FROM public.tokens)
 AND NOT EXISTS (SELECT 1 FROM public.billing_finalizations)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger_operations)
 AS epoch_empty_ok
\gset
\if :epoch_empty_ok
\else
\echo Refused: this fixture must be unseeded; original data will not be changed.
SELECT 1/0;
\endif

-- Only the actual policy owner may witness and lock its separate table. The
-- pinned installer assumes that role briefly; runtime's SELECT ACL is untouched.
SET LOCAL ROLE :"epoch_policy_owner";
LOCK TABLE public.billing_account_admission_policies IN SHARE MODE;
SELECT current_user=:'epoch_policy_owner'
 AND NOT EXISTS (SELECT 1 FROM public.billing_account_admission_policies) AS epoch_policy_empty_ok
\gset
\if :epoch_policy_empty_ok
\else
\echo Refused: policy is not empty or independent owner cannot be verified.
SELECT 1/0;
\endif
RESET ROLE;

CREATE SCHEMA newapi_account_admission_control_v1 AUTHORIZATION :"epoch_owner";
SET LOCAL ROLE :"epoch_owner";
REVOKE ALL ON SCHEMA newapi_account_admission_control_v1 FROM PUBLIC;
REVOKE ALL ON SCHEMA newapi_account_admission_control_v1 FROM :"epoch_runtime";
GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO :"epoch_runtime";

CREATE TABLE newapi_account_admission_control_v1.writer_epoch (
    singleton boolean PRIMARY KEY CONSTRAINT billing_aa_epoch_singleton CHECK (singleton),
    phase text NOT NULL CONSTRAINT billing_aa_epoch_v1_closed_seal CHECK (phase='closed'),
    generation bigint NOT NULL CONSTRAINT billing_aa_epoch_v1_generation CHECK (generation>0),
    login_oid oid NOT NULL CONSTRAINT billing_aa_epoch_v1_writer CHECK (login_oid<>0::oid),
    candidate_sha256 text NOT NULL CONSTRAINT billing_aa_epoch_v1_candidate CHECK (candidate_sha256 ~ '^[0-9a-f]{64}$'),
    retired_login_ids text NOT NULL CONSTRAINT billing_aa_epoch_v1_retired CHECK (
        retired_login_ids ~ '^\[[1-9][0-9]{0,9}(,[1-9][0-9]{0,9}){0,15}\]$')
);
REVOKE ALL ON TABLE newapi_account_admission_control_v1.writer_epoch FROM PUBLIC;
REVOKE ALL ON TABLE newapi_account_admission_control_v1.writer_epoch FROM :"epoch_runtime";
INSERT INTO newapi_account_admission_control_v1.writer_epoch
 (singleton,phase,generation,login_oid,candidate_sha256,retired_login_ids)
SELECT true,'closed',1,r.oid,:'admission_candidate_sha256',:'admission_retired_login_ids'
FROM pg_roles r WHERE r.rolname=:'epoch_runtime';

CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch(
 p_generation bigint,p_candidate text,p_retired text)
RETURNS TABLE(system_identifier text,database_oid oid,login_oid oid,generation bigint)
LANGUAGE plpgsql VOLATILE PARALLEL UNSAFE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $epochbody$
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
$epochbody$;
REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC;
REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM :"epoch_runtime";
GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO :"epoch_runtime";

-- Fail the whole transaction if an installer default ACL leaked. Capturing the
-- exact pinned body and checking actual LOGIN happens again in the verifier.
SELECT current_user=:'epoch_owner' AND NOT control.rolcanlogin AND n.nspowner=control.oid
 AND c.relowner=control.oid AND p.proowner=control.oid AND p.prosecdef
 AND encode(sha256(convert_to(p.prosrc,'UTF8')),'hex')='8d196a19630c048a1b0c8dbf5bc46d89a2906e9ce2110d2f5f25b9427ed03e2f'
 AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(n.nspacl,acldefault('n',n.nspowner))) x
  WHERE x.grantee NOT IN (control.oid,runtime.oid) OR (x.grantee=runtime.oid AND (x.is_grantable OR x.privilege_type<>'USAGE')))
 AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) x
  WHERE x.grantee NOT IN (control.oid,runtime.oid) OR (x.grantee=runtime.oid AND (x.is_grantable OR x.privilege_type<>'EXECUTE')))
 AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(c.relacl,acldefault('r',c.relowner))) x WHERE x.grantee<>control.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_attribute col WHERE col.attrelid=c.oid AND col.attnum>0 AND col.attacl IS NOT NULL)
 AND has_schema_privilege(runtime.oid,n.oid,'USAGE')
 AND has_function_privilege(runtime.oid,p.oid,'EXECUTE')
 AND NOT has_table_privilege(runtime.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND (SELECT count(*) FROM newapi_account_admission_control_v1.writer_epoch)=1
 AND EXISTS (SELECT 1 FROM newapi_account_admission_control_v1.writer_epoch w
   WHERE w.singleton AND w.phase='closed' AND w.generation=1 AND w.login_oid=runtime.oid
   AND w.candidate_sha256=:'admission_candidate_sha256' AND w.retired_login_ids=:'admission_retired_login_ids')
 AS epoch_created_ok
FROM pg_namespace n JOIN pg_roles control ON control.oid=n.nspowner
JOIN pg_roles runtime ON runtime.rolname=:'epoch_runtime'
JOIN pg_class c ON c.oid='newapi_account_admission_control_v1.writer_epoch'::regclass
JOIN pg_proc p ON p.oid='newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text)'::regprocedure
WHERE n.nspname='newapi_account_admission_control_v1'
\gset
\if :epoch_created_ok
\else
\echo Refused: unexpected control scope, ACL, or singleton contents; transaction will roll back.
SELECT 1/0;
\endif
COMMIT;
\echo Closed epoch source installed. Installer credentials are not yet sealed; no funding writer is authorized.
