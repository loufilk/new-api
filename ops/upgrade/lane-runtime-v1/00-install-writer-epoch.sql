-- Explicit production writer handoff on fresh control schemas. Run offline as
-- the database maintenance owner after terminating retired writers. Roles and
-- cluster pg_control_system permissions must already be provisioned. All OIDs,
-- system identity and binary digest are supplied by the operator, not inferred
-- from a fixture database name. Existing control schemas are never overwritten.
\set ON_ERROR_STOP on
\set VERBOSITY terse
\pset pager off
BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path=pg_catalog;
SET LOCAL lock_timeout='3s';
SET LOCAL statement_timeout='30s';
SELECT coalesce(
 c.system_identifier::text=:'lane_system_identifier' AND d.oid=:'lane_database_oid'::oid
 AND current_setting('server_version_num')='180006' AND current_setting('fsync')='on'
 AND current_setting('full_page_writes')='on' AND current_setting('synchronous_commit')='on'
 AND current_setting('max_prepared_transactions')='0' AND NOT pg_is_in_recovery()
 AND :'lane_generation'::bigint>0 AND :'lane_candidate_sha256'~'^[a-f0-9]{64}$'
 AND :'lane_candidate_sha256'<>repeat('0',64) AND r.rolcanlogin AND r.oid<>o.oid AND r.oid<>p.oid AND o.oid<>p.oid
 AND d.datdba NOT IN(r.oid,o.oid,p.oid) AND NOT(r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls OR r.rolreplication)
 AND NOT(o.rolcanlogin OR o.rolsuper OR o.rolcreatedb OR o.rolcreaterole OR o.rolbypassrls OR o.rolreplication)
 AND NOT(p.rolcanlogin OR p.rolsuper OR p.rolcreatedb OR p.rolcreaterole OR p.rolbypassrls OR p.rolreplication)
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.roleid IN(r.oid,o.oid,p.oid) OR m.member IN(r.oid,o.oid,p.oid))
 AND NOT has_database_privilege(r.oid,d.oid,'CREATE,TEMPORARY')
 AND NOT has_schema_privilege(r.oid,'public','CREATE')
 AND NOT EXISTS(SELECT 1 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace
   WHERE n.nspname='public' AND t.relname IN('users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations','options','channels')
   AND (t.relowner=r.oid OR has_table_privilege(r.oid,t.oid,'TRUNCATE,TRIGGER,REFERENCES,MAINTAIN') OR has_any_column_privilege(r.oid,t.oid,'REFERENCES')))
 AND NOT has_function_privilege(r.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND has_function_privilege(o.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity a WHERE a.datid=d.oid AND a.pid<>pg_backend_pid())
 AND to_regnamespace('newapi_account_admission_control_v1') IS NULL
 AND to_regclass('public.billing_account_admission_policies') IS NULL
 AND NOT EXISTS(SELECT 1 FROM pg_prepared_xacts WHERE database=current_database()),false) AS writer_install_ok
FROM pg_database d JOIN pg_roles r ON r.rolname=:'lane_runtime'
 JOIN pg_roles o ON o.rolname=:'lane_owner' JOIN pg_roles p ON p.rolname=:'lane_policy_owner'
 CROSS JOIN pg_control_system() c WHERE d.datname=current_database()
\gset
\if :writer_install_ok
\else
\echo Refused: database identity, roles, privileges, writer presence, or existing schema.
SELECT 1/0;
\endif
WITH roster AS(SELECT v::bigint id,ord FROM jsonb_array_elements_text(:'lane_retired_login_ids'::jsonb) WITH ORDINALITY x(v,ord))
SELECT count(*) BETWEEN 1 AND 16 AND count(DISTINCT id)=count(*)
 AND '['||string_agg(id::text,',' ORDER BY id)||']'=:'lane_retired_login_ids'
 AND bool_and(r.oid IS NOT NULL AND NOT(r.rolcanlogin OR r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls OR r.rolreplication)
 AND NOT has_database_privilege(r.oid,current_database(),'CONNECT,CREATE,TEMPORARY')
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.roleid=r.oid OR m.member=r.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity a WHERE a.usesysid=r.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN('r','p','v','m','f')
   AND (c.relowner=r.oid OR has_table_privilege(r.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN') OR has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE,REFERENCES')))) AS retired_ok
FROM roster LEFT JOIN pg_roles r ON r.oid::bigint=roster.id
\gset
\if :retired_ok
\else
\echo Refused: retired login roster has live privileges or sessions.
SELECT 1/0;
\endif
CREATE TABLE public.billing_account_admission_policies(
 user_id bigint PRIMARY KEY CHECK(user_id>0),enabled boolean NOT NULL DEFAULT false,
 max_pending integer NOT NULL CHECK(max_pending BETWEEN 1 AND 4096),
 max_reserved_quota bigint NOT NULL CHECK(max_reserved_quota BETWEEN 1 AND 2147483647),revision bigint NOT NULL CHECK(revision>0)
);
ALTER TABLE public.billing_account_admission_policies OWNER TO :"lane_policy_owner";
REVOKE ALL ON public.billing_account_admission_policies FROM PUBLIC,:"lane_runtime";
GRANT SELECT ON public.billing_account_admission_policies TO :"lane_runtime";
CREATE INDEX idx_billing_finalizations_admission_open_user_req ON public.billing_finalizations(user_id)
 WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded';
CREATE SCHEMA newapi_account_admission_control_v1 AUTHORIZATION :"lane_owner";
REVOKE ALL ON SCHEMA newapi_account_admission_control_v1 FROM PUBLIC;
GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO :"lane_runtime";
CREATE TABLE newapi_account_admission_control_v1.writer_epoch(
 singleton boolean PRIMARY KEY CHECK(singleton),phase text NOT NULL CHECK(phase IN('qualified','stopped')),
 generation bigint NOT NULL CHECK(generation>0),login_oid oid NOT NULL CHECK(login_oid<>0::oid),
 candidate_sha256 text NOT NULL CHECK(candidate_sha256~'^[a-f0-9]{64}$'),retired_login_ids text NOT NULL
 CHECK(retired_login_ids~'^\[[1-9][0-9]{0,9}(,[1-9][0-9]{0,9}){0,15}\]$')
);
ALTER TABLE newapi_account_admission_control_v1.writer_epoch OWNER TO :"lane_owner";
REVOKE ALL ON newapi_account_admission_control_v1.writer_epoch FROM PUBLIC,:"lane_runtime";
INSERT INTO newapi_account_admission_control_v1.writer_epoch
 SELECT true,'qualified',:'lane_generation'::bigint,oid,:'lane_candidate_sha256',:'lane_retired_login_ids' FROM pg_roles WHERE rolname=:'lane_runtime';
CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch(p_generation bigint,p_candidate text,p_retired text)
RETURNS TABLE(system_identifier text,database_oid oid,login_oid oid,generation bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $epoch_body$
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
$epoch_body$;
ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) OWNER TO :"lane_owner";
REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC,:"lane_runtime";
GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO :"lane_runtime";
COMMIT;
