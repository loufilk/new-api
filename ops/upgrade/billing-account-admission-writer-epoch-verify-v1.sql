-- Post-seal acceptance witness for the isolated CLOSED fixture only.
-- Exact refusal is required; a missing or failed routine is not a pass.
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
\if :{?admission_candidate_sha256}
\else
SELECT 1/0 AS missing_admission_candidate_sha256;
\endif
\if :{?admission_retired_login_ids}
\else
SELECT 1/0 AS missing_admission_retired_login_ids;
\endif

-- The planned refusal takes a real row lock before it errors. No persistent
-- mutation is performed. Do not fake this with a read-only transaction.
BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL statement_timeout = '5s';
SET LOCAL lock_timeout = '1s';
SET LOCAL idle_in_transaction_session_timeout = '4s';
SET LOCAL transaction_timeout = '12s';

SELECT coalesce(
 :'admission_fixture_id' ~ '^[0-9a-f]{32}$'
 AND :'admission_fixture_port' ~ '^[0-9]{4,5}$'
 AND :'admission_candidate_sha256' ~ '^[0-9a-f]{64}$'
 AND :'admission_candidate_sha256'<>pg_catalog.repeat('0',64)
 AND :'admission_retired_login_ids' ~ '^\[[1-9][0-9]{0,9}(,[1-9][0-9]{0,9}){0,15}\]$'
 AND pg_catalog.current_schemas(true) OPERATOR(pg_catalog.=) ARRAY['pg_catalog','public']::pg_catalog.name[]
 AND pg_catalog.current_database()='newapi_aa_'||:'admission_fixture_id'
 AND pg_catalog.shobj_description(d.oid,'pg_database')='newapi-admission-isolated-v1:'||:'admission_fixture_id'
 AND current_user=session_user AND session_user='newapi_aa_runtime_'||:'admission_fixture_id'
 AND installer.rolname='newapi_aa_install_'||:'admission_fixture_id'
 AND runtime.rolcanlogin AND NOT control.rolcanlogin AND NOT policy.rolcanlogin AND NOT installer.rolcanlogin
 AND 4=(SELECT count(*) FROM pg_catalog.pg_roles r WHERE r.oid IN (installer.oid,runtime.oid,control.oid,policy.oid)
  AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolbypassrls OR r.rolreplication))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member IN (installer.oid,runtime.oid,control.oid,policy.oid)
  OR m.roleid IN (installer.oid,runtime.oid,control.oid,policy.oid))
 AND pg_catalog.has_database_privilege(runtime.oid,d.oid,'CONNECT')
 AND NOT pg_catalog.has_database_privilege(runtime.oid,d.oid,'CREATE,TEMPORARY')
 AND NOT pg_catalog.has_database_privilege(control.oid,d.oid,'CONNECT,CREATE,TEMPORARY')
 AND NOT pg_catalog.has_schema_privilege(runtime.oid,'public','CREATE')
 AND NOT pg_catalog.has_schema_privilege(policy.oid,'public','CREATE')
 AND NOT pg_catalog.has_schema_privilege(control.oid,'public','CREATE')
 AND pg_catalog.has_function_privilege(control.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT pg_catalog.has_function_privilege(runtime.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT pg_catalog.has_function_privilege(installer.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND pg_catalog.inet_server_addr()='127.0.0.1'::pg_catalog.inet
 AND pg_catalog.inet_server_port()=:'admission_fixture_port'::integer
 AND pg_catalog.inet_server_port() BETWEEN 1024 AND 65535 AND NOT pg_catalog.pg_is_in_recovery()
 AND pg_catalog.current_setting('server_version_num')='180006' AND pg_catalog.current_setting('fsync')='on'
 AND pg_catalog.current_setting('full_page_writes')='on' AND pg_catalog.current_setting('synchronous_commit')='on'
 AND pg_catalog.current_setting('max_prepared_transactions')='0'
 AND pg_catalog.current_setting('transaction_isolation')='read committed' AND pg_catalog.current_setting('transaction_read_only')='off'
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity s WHERE s.datid=d.oid AND s.pid<>pg_catalog.pg_backend_pid()),
 false) AS epoch_sealed_session_ok
FROM pg_catalog.pg_database d
JOIN pg_catalog.pg_roles installer ON installer.oid=d.datdba
JOIN pg_catalog.pg_roles runtime ON runtime.rolname=session_user
JOIN pg_catalog.pg_roles control ON control.rolname='newapi_aa_epoch_'||:'admission_fixture_id'
JOIN pg_catalog.pg_roles policy ON policy.rolname='newapi_aa_policy_'||:'admission_fixture_id'
WHERE d.datname=pg_catalog.current_database()
\gset
\if :epoch_sealed_session_ok
\else
\echo Refused: unexpected instance/runtime or installer has not been independently sealed.
SELECT 1/0;
\endif

SELECT coalesce(n.nspowner=control.oid AND c.relnamespace=n.oid AND p.pronamespace=n.oid
 AND c.relowner=control.oid AND c.relkind='r' AND c.relpersistence='p'
 AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND p.proowner=control.oid AND p.prosecdef AND p.proretset AND p.prokind='f'
 AND p.provolatile='v' AND p.proparallel='u' AND lang.lanname='plpgsql'
 AND p.prosupport::pg_catalog.oid=0::pg_catalog.oid
 AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']::pg_catalog.text[]
 AND pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')='c951bce354d9d26412eb37bc123e145a7308f0087614e50e4b8029a90108bacc'
 AND EXISTS (SELECT 1 FROM pg_catalog.pg_constraint z WHERE z.conrelid=c.oid
  AND z.conname='billing_aa_epoch_v1_closed_seal' AND z.contype='c' AND z.convalidated
  AND pg_catalog.regexp_replace(pg_catalog.pg_get_expr(z.conbin,z.conrelid),'[[:space:]()]','','g')='phase=''closed''::text')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite r WHERE r.ev_class=c.oid)
 AND pg_catalog.has_schema_privilege(runtime.oid,n.oid,'USAGE')
 AND NOT pg_catalog.has_schema_privilege(runtime.oid,n.oid,'CREATE')
 AND pg_catalog.has_function_privilege(runtime.oid,p.oid,'EXECUTE')
 AND NOT pg_catalog.has_table_privilege(runtime.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT pg_catalog.has_any_column_privilege(runtime.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute col WHERE col.attrelid=c.oid AND col.attnum>0 AND col.attacl IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(n.nspacl,pg_catalog.acldefault('n',n.nspowner))) x
  WHERE x.grantee NOT IN (control.oid,runtime.oid) OR (x.grantee=runtime.oid AND (x.is_grantable OR x.privilege_type<>'USAGE')))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) x
  WHERE x.grantee NOT IN (control.oid,runtime.oid) OR (x.grantee=runtime.oid AND (x.is_grantable OR x.privilege_type<>'EXECUTE')))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(c.relacl,pg_catalog.acldefault('r',c.relowner))) x WHERE x.grantee<>control.oid),
 false) AS epoch_exact_control_ok
FROM pg_catalog.pg_namespace n
JOIN pg_catalog.pg_roles control ON control.rolname='newapi_aa_epoch_'||:'admission_fixture_id'
JOIN pg_catalog.pg_roles runtime ON runtime.rolname=session_user
JOIN pg_catalog.pg_class c ON c.oid=pg_catalog.to_regclass('newapi_account_admission_control_v1.writer_epoch')
JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(
 'newapi_account_admission_control_v1.require_writer_epoch(pg_catalog.int8,pg_catalog.text,pg_catalog.text)')
JOIN pg_catalog.pg_language lang ON lang.oid=p.prolang
WHERE n.nspname='newapi_account_admission_control_v1'
\gset
\if :epoch_exact_control_ok
\else
\echo Refused: exact control-body digest, privileges, or CLOSED seal do not match.
SELECT 1/0;
\endif

-- Distinguish our fixed PG exception from syntax/errors/incorrect grants.
SAVEPOINT closed_probe;
\set ON_ERROR_STOP off
SELECT count(*) FROM newapi_account_admission_control_v1.require_writer_epoch(
 1,:'admission_candidate_sha256',:'admission_retired_login_ids');
\set epoch_probe_state :SQLSTATE
\set epoch_probe_message :LAST_ERROR_MESSAGE
\set ON_ERROR_STOP on
ROLLBACK TO SAVEPOINT closed_probe;
SELECT :'epoch_probe_state'='42501' AND :'epoch_probe_message'='ordinary_admission_epoch_denied'
 AND NOT EXISTS (SELECT 1 FROM public.billing_account_admission_policies) AS epoch_closed_witness_ok
\gset
\if :epoch_closed_witness_ok
\else
\echo Refused: closed seal did not produce its explicit refusal through the real runtime identity.
SELECT 1/0;
\endif
ROLLBACK;
\echo Closed-only witness passed. No account, request, or writer was selected.
