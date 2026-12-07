-- Standalone, fresh disposable PostgreSQL 18.6 only. See companion runbook.
-- Not startup, AutoMigrate, a rollout gate, or a policy seed.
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

BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL lock_timeout = '1s';
SET LOCAL statement_timeout = '20s';
SET LOCAL idle_in_transaction_session_timeout = '5s';
SET LOCAL transaction_timeout = '40s';
SELECT 'newapi_aa_runtime_'||:'admission_fixture_id' AS admission_runtime,
       'newapi_aa_policy_'||:'admission_fixture_id' AS admission_policy_owner
\gset

-- Bootstrap supplies a fresh independently owned cluster receipt and an exact
-- temporary SET-only membership; this script cannot create or change roles.
SELECT coalesce(
    :'admission_fixture_id' ~ '^[0-9a-f]{32}$'
    AND :'admission_fixture_port' ~ '^[0-9]{4,5}$'
    AND :'admission_system_identifier' ~ '^[0-9]{1,20}$'
    AND current_database() = 'newapi_aa_'||:'admission_fixture_id'
    AND shobj_description(d.oid, 'pg_database') = 'newapi-admission-isolated-v1:'||:'admission_fixture_id'
    AND session_user = 'newapi_aa_install_'||:'admission_fixture_id'
    AND current_user = session_user
    AND installer.rolname = session_user
    AND installer.rolcanlogin AND runtime.rolcanlogin AND NOT policy.rolcanlogin
    AND 3 = (SELECT count(*) FROM pg_roles r WHERE r.oid IN (installer.oid,runtime.oid,policy.oid)
      AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolbypassrls OR r.rolreplication))
    AND ns.nspowner NOT IN (policy.oid,runtime.oid)
    AND EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.roleid=policy.oid AND m.member=installer.oid
      AND m.set_option AND NOT m.inherit_option AND NOT m.admin_option)
    AND 1 = (SELECT count(*) FROM pg_auth_members m
      WHERE m.roleid IN (installer.oid,runtime.oid,policy.oid) OR m.member IN (installer.oid,runtime.oid,policy.oid))
    AND has_database_privilege(runtime.oid,d.oid,'CONNECT')
    AND NOT has_database_privilege(runtime.oid,d.oid,'CREATE,TEMPORARY')
    AND NOT has_database_privilege(policy.oid,d.oid,'CONNECT,CREATE,TEMPORARY')
    AND has_schema_privilege(runtime.oid,ns.oid,'USAGE')
    AND NOT has_schema_privilege(runtime.oid,ns.oid,'CREATE')
    AND has_schema_privilege(policy.oid,ns.oid,'USAGE')
    AND has_schema_privilege(policy.oid,ns.oid,'CREATE')
    AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(d.datacl,acldefault('d',d.datdba))) a WHERE a.grantee=0)
    AND NOT EXISTS (SELECT 1 FROM aclexplode(coalesce(ns.nspacl,acldefault('n',ns.nspowner))) a WHERE a.grantee=0)
    AND inet_server_addr()='127.0.0.1'::inet
    AND inet_server_port()=:'admission_fixture_port'::integer AND inet_server_port() BETWEEN 1024 AND 65535
    AND ctrl.system_identifier::text=:'admission_system_identifier'
    AND current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
    AND current_setting('transaction_isolation')='read committed' AND current_setting('transaction_read_only')='off'
    AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
    AND current_setting('synchronous_commit')='on' AND current_setting('max_prepared_transactions')='0'
    AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.datid=d.oid AND a.pid<>pg_backend_pid()
      )
    AND NOT EXISTS (SELECT 1 FROM pg_event_trigger)
    AND NOT EXISTS (SELECT 1 FROM pg_foreign_server), false) AS admission_scope_ok
FROM pg_database d
JOIN pg_roles installer ON installer.oid=d.datdba
JOIN pg_roles runtime ON runtime.rolname=:'admission_runtime'
JOIN pg_roles policy ON policy.rolname=:'admission_policy_owner'
JOIN pg_namespace ns ON ns.nspname='public'
CROSS JOIN pg_control_system() ctrl
WHERE d.datname=current_database()
\gset
\if :admission_scope_ok
\else
\echo Refused: fixture identity, roles, durability or session do not match.
SELECT 1/0;
\endif

SELECT to_regclass('public.billing_account_admission_policies') IS NULL
 AND to_regtype('public.billing_account_admission_policies') IS NULL
 AND to_regclass('public.idx_billing_finalizations_admission_open_user_req') IS NULL
 AND 5 = (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  WHERE n.nspname='public'
  AND c.relname IN ('billing_finalizations','users','tokens','balance_ledger','balance_ledger_operations')
  AND c.relkind='r' AND c.relpersistence='p'
  AND c.relowner=(SELECT oid FROM pg_roles WHERE rolname=session_user)
  AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
  AND NOT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
  AND NOT EXISTS (SELECT 1 FROM pg_rewrite rw WHERE rw.ev_class=c.oid))
 AND 6 = (SELECT count(*) FROM pg_attribute a
  WHERE a.attrelid=to_regclass('public.billing_finalizations') AND a.attnum>0 AND NOT a.attisdropped AND a.attnotnull
  AND ((a.attname IN ('user_id','pre_consumed','source_held') AND a.atttypid='int8'::regtype)
    OR (a.attname IN ('request_id','source','state') AND a.atttypid='varchar'::regtype)))
 AS admission_base_ok
\gset
\if :admission_base_ok
\else
\echo Refused: unexpected financial relations or pre-existing admission objects.
SELECT 1/0;
\endif

-- Offline index on the unseeded fixture only; protect the empty-table witness
-- against new concurrent DML until commit. No prime-time concurrent migration.
LOCK TABLE public.billing_finalizations, public.users, public.tokens,
  public.balance_ledger_operations, public.balance_ledger IN SHARE MODE;
SELECT NOT EXISTS (SELECT 1 FROM public.billing_finalizations)
 AND NOT EXISTS (SELECT 1 FROM public.users)
 AND NOT EXISTS (SELECT 1 FROM public.tokens)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger_operations)
 AND NOT EXISTS (SELECT 1 FROM public.balance_ledger)
 AS admission_empty_ok
\gset
\if :admission_empty_ok
\else
\echo Refused: fixture financial tables are not empty; nothing is deleted or repaired.
SELECT 1/0;
\endif

CREATE TABLE public.billing_account_admission_policies (
    user_id bigint PRIMARY KEY CONSTRAINT billing_aa_v1_user CHECK (user_id > 0),
    enabled boolean NOT NULL DEFAULT false,
    max_pending integer NOT NULL CONSTRAINT billing_aa_v1_pending CHECK (max_pending BETWEEN 1 AND 4096),
    max_reserved_quota bigint NOT NULL CONSTRAINT billing_aa_v1_quota CHECK (max_reserved_quota BETWEEN 1 AND 2147483647),
    revision bigint NOT NULL CONSTRAINT billing_aa_v1_revision CHECK (revision > 0)
);
REVOKE ALL ON TABLE public.billing_account_admission_policies FROM PUBLIC;
REVOKE ALL ON TABLE public.billing_account_admission_policies FROM :"admission_runtime";
GRANT SELECT ON TABLE public.billing_account_admission_policies TO :"admission_runtime";

CREATE INDEX idx_billing_finalizations_admission_open_user_req
 ON public.billing_finalizations USING btree (user_id, request_id)
 INCLUDE (source, state, pre_consumed, source_held)
 WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded';

-- The policy is never owned by a LOGIN, runtime or installer. The temporary
-- membership authorizes only this reviewed isolated handoff, not runtime DDL.
ALTER TABLE public.billing_account_admission_policies OWNER TO :"admission_policy_owner";
SET LOCAL ROLE :"admission_policy_owner";
SELECT p.oid<>r.oid AND c.relowner=p.oid AND NOT p.rolcanlogin
 AND has_table_privilege(r.oid,c.oid,'SELECT')
 AND NOT has_table_privilege(r.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE,REFERENCES')
 AND NOT EXISTS (SELECT 1 FROM aclexplode(c.relacl) a
  WHERE a.grantee NOT IN (p.oid,r.oid)
  OR (a.grantee=r.oid AND (a.privilege_type<>'SELECT' OR a.is_grantable)))
 AND 1 = (SELECT count(*) FROM aclexplode(c.relacl) a WHERE a.grantee=r.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND a.attacl IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM public.billing_account_admission_policies)
 AS admission_install_ok
FROM pg_class c JOIN pg_roles p ON p.rolname=current_user
JOIN pg_roles r ON r.rolname=:'admission_runtime'
WHERE c.oid='public.billing_account_admission_policies'::regclass
\gset
\if :admission_install_ok
\else
\echo Refused: unexpected owner, ACL or rows; installation will roll back.
SELECT 1/0;
\endif
COMMIT;
\echo Installed empty isolated admission schema and index. Bootstrap sealing and runtime proof still required.
