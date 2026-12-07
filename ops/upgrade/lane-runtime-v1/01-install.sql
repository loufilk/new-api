-- Offline, fresh-only production installer. Requires the independently
-- installed ordinary writer epoch; 00-install-writer-epoch.sql creates one on
-- a fresh database. It never unseals or replaces a lane-v1 experiment schema.
\set ON_ERROR_STOP on
\set VERBOSITY terse
\pset pager off
BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path=pg_catalog;
SET LOCAL lock_timeout='3s';
SET LOCAL statement_timeout='60s';

SELECT coalesce(
 current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
 AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
 AND current_setting('synchronous_commit')='on' AND current_setting('max_prepared_transactions')='0'
 AND c.system_identifier::text=:'lane_system_identifier' AND d.oid=:'lane_database_oid'::oid
 AND d.datdba NOT IN (r.oid,o.oid) AND r.rolcanlogin AND r.oid<>o.oid
 AND NOT(r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT(o.rolcanlogin OR o.rolsuper OR o.rolcreatedb OR o.rolcreaterole OR o.rolreplication OR o.rolbypassrls)
 AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.roleid IN(r.oid,o.oid) OR m.member IN(r.oid,o.oid))
 AND NOT has_database_privilege(r.oid,d.oid,'CREATE,TEMPORARY')
 AND NOT has_schema_privilege(r.oid,'public','CREATE')
 AND NOT EXISTS(SELECT 1 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace
   WHERE n.nspname='public' AND t.relname IN('users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations','options','channels')
   AND (t.relowner=r.oid OR has_table_privilege(r.oid,t.oid,'TRUNCATE,TRIGGER,REFERENCES,MAINTAIN') OR has_any_column_privilege(r.oid,t.oid,'REFERENCES')))
 AND NOT has_function_privilege(r.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND has_function_privilege(o.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity a WHERE a.datid=d.oid AND a.pid<>pg_backend_pid())
 AND to_regnamespace('newapi_funded_lane_control_v1') IS NULL
 AND to_regclass('public.billing_lane_grants_v1') IS NULL
 AND NOT EXISTS(SELECT 1 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname='public' AND t.relname LIKE 'billing_lane_%')
 AND NOT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.billing_finalizations'::regclass AND attname LIKE 'lane_%_v1' AND NOT attisdropped)
 AND EXISTS(SELECT 1 FROM pg_namespace WHERE nspname='newapi_account_admission_control_v1' AND nspowner=o.oid)
 AND EXISTS(SELECT 1 FROM newapi_account_admission_control_v1.writer_epoch e WHERE e.singleton AND e.phase='qualified'
   AND e.generation=:'lane_generation'::bigint AND e.login_oid=r.oid AND e.candidate_sha256=:'lane_candidate_sha256'
   AND e.retired_login_ids=:'lane_retired_login_ids')
 AND NOT EXISTS(SELECT 1 FROM pg_prepared_xacts WHERE database=current_database()),false) AS lane_install_ok
FROM pg_database d JOIN pg_roles r ON r.rolname=:'lane_runtime'
JOIN pg_roles o ON o.rolname=:'lane_owner' CROSS JOIN pg_control_system() c
WHERE d.datname=current_database()
\gset
\if :lane_install_ok
\else
\echo Refused: wrong identity, active sessions, privileges, writer epoch, or pre-existing lane schema.
SELECT 1/0;
\endif

CREATE SCHEMA newapi_funded_lane_control_v1 AUTHORIZATION :"lane_owner";
REVOKE ALL ON SCHEMA newapi_funded_lane_control_v1 FROM PUBLIC;
GRANT USAGE ON SCHEMA newapi_funded_lane_control_v1 TO :"lane_runtime";
CREATE TABLE newapi_funded_lane_control_v1.installation(
 singleton boolean PRIMARY KEY CHECK(singleton),version text NOT NULL CHECK(version='funded-lane-v1'),
 phase text NOT NULL CHECK(phase IN('active','stopped')),system_identifier text NOT NULL,database_oid oid NOT NULL,
 login_oid oid NOT NULL,generation bigint NOT NULL CHECK(generation>0),candidate_sha256 text NOT NULL CHECK(candidate_sha256~'^[a-f0-9]{64}$')
);
INSERT INTO newapi_funded_lane_control_v1.installation
 SELECT true,'funded-lane-v1','active',:'lane_system_identifier',:'lane_database_oid'::oid,r.oid,:'lane_generation'::bigint,:'lane_candidate_sha256'
 FROM pg_roles r WHERE r.rolname=:'lane_runtime';
CREATE TABLE newapi_funded_lane_control_v1.accounts(
 user_id bigint PRIMARY KEY REFERENCES public.users(id),enabled boolean NOT NULL,
 policy_revision bigint NOT NULL CHECK(policy_revision>0),
 max_pending integer NOT NULL CHECK(max_pending BETWEEN 1 AND 4096),
 max_reserved_quota bigint NOT NULL CHECK(max_reserved_quota BETWEEN 1 AND 2147483647)
);
CREATE TABLE newapi_funded_lane_control_v1.transfer_intents(
 prepared_xid xid8 PRIMARY KEY,kind text NOT NULL CHECK(kind IN('allocation','return')),
 user_id bigint NOT NULL,lane_id text NOT NULL,funding_epoch bigint NOT NULL,transfer_id text NOT NULL,
 max_pending integer NOT NULL,max_reserved_quota bigint NOT NULL,
 CHECK(lane_id~'^[A-Za-z0-9_-]{1,64}$' AND transfer_id~'^[A-Za-z0-9_-]{1,64}$')
);

\ir 02-financial-schema.sql
\ir 03-runtime-authority.sql
\ir 06-log-pending-schema.sql

-- Ownership is transferred only after all contracts exist in this transaction.
SELECT format('ALTER TABLE %I.%I OWNER TO %I',n.nspname,c.relname,:'lane_owner')
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE c.relkind='r' AND (n.nspname='newapi_funded_lane_control_v1' OR (n.nspname='public' AND c.relname LIKE 'billing_lane_%'))
\gexec
SELECT format('ALTER FUNCTION %s OWNER TO %I',p.oid::regprocedure,:'lane_owner')
FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
WHERE n.nspname='newapi_funded_lane_control_v1' OR (n.nspname='public' AND (p.proname LIKE '%billing_lane%_v1' OR p.proname LIKE '%lane_%_v1'))
\gexec
SELECT format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',p.oid::regprocedure)
FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
WHERE n.nspname='newapi_funded_lane_control_v1' OR (n.nspname='public' AND (p.proname LIKE '%billing_lane%_v1' OR p.proname LIKE '%lane_%_v1'))
\gexec
SELECT format('GRANT EXECUTE ON FUNCTION %s TO %I',p.oid::regprocedure,:'lane_runtime')
FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
WHERE n.nspname='newapi_funded_lane_control_v1' OR (n.nspname='public' AND (p.proname LIKE '%billing_lane%_v1' OR p.proname LIKE '%lane_%_v1'))
\gexec
REVOKE ALL ON ALL TABLES IN SCHEMA newapi_funded_lane_control_v1 FROM PUBLIC,:"lane_runtime";
GRANT SELECT ON newapi_funded_lane_control_v1.accounts TO :"lane_runtime";
GRANT SELECT ON public.billing_account_admission_policies,public.users,public.tokens,public.billing_finalizations TO :"lane_owner";
GRANT UPDATE(id) ON public.users TO :"lane_owner";
SELECT format('REVOKE ALL ON TABLE public.%I FROM PUBLIC,%I',c.relname,:'lane_runtime') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r' AND c.relname LIKE 'billing_lane_%'
\gexec
SELECT format('GRANT SELECT,INSERT,UPDATE ON TABLE public.%I TO %I',c.relname,:'lane_runtime') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r' AND c.relname LIKE 'billing_lane_%'
\gexec
GRANT DELETE ON public.billing_lane_projection_pending_v1,public.billing_lane_log_pending_v1 TO :"lane_runtime";
COMMIT;
