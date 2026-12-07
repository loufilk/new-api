-- Read-only post-install witness. Connect directly as the real isolated
-- runtime LOGIN after a separate bootstrap operator seals the installer.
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

BEGIN ISOLATION LEVEL READ COMMITTED READ ONLY;
-- Do not override search_path, assume another role, or borrow installer ACLs.
SET LOCAL lock_timeout = '1s';
SET LOCAL statement_timeout = '8s';
SET LOCAL idle_in_transaction_session_timeout = '5s';
SET LOCAL transaction_timeout = '20s';

SELECT coalesce(
 :'admission_fixture_id' ~ '^[0-9a-f]{32}$'
 AND :'admission_fixture_port' ~ '^[0-9]{4,5}$'
 AND current_database() = 'newapi_aa_'||:'admission_fixture_id'
 AND pg_catalog.shobj_description(d.oid,'pg_database') = 'newapi-admission-isolated-v1:'||:'admission_fixture_id'
 AND session_user = 'newapi_aa_runtime_'||:'admission_fixture_id'
 AND current_user = session_user
 AND installer.rolname = 'newapi_aa_install_'||:'admission_fixture_id'
 AND NOT installer.rolcanlogin AND NOT policy.rolcanlogin AND runtime.rolcanlogin
 AND 3 = (SELECT count(*) FROM pg_catalog.pg_roles r WHERE r.oid IN (installer.oid,policy.oid,runtime.oid)
   AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolbypassrls OR r.rolreplication))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
   WHERE m.member IN (installer.oid,policy.oid,runtime.oid) OR m.roleid IN (installer.oid,policy.oid,runtime.oid))
 AND ns.nspowner NOT IN (policy.oid,runtime.oid)
 AND pg_catalog.has_schema_privilege(runtime.oid,ns.oid,'USAGE')
 AND NOT pg_catalog.has_schema_privilege(runtime.oid,ns.oid,'CREATE')
 AND NOT pg_catalog.has_schema_privilege(policy.oid,ns.oid,'CREATE')
 AND pg_catalog.has_database_privilege(runtime.oid,d.oid,'CONNECT')
 AND NOT pg_catalog.has_database_privilege(runtime.oid,d.oid,'CREATE,TEMPORARY')
 AND NOT pg_catalog.has_database_privilege(policy.oid,d.oid,'CONNECT,CREATE,TEMPORARY')
 AND NOT pg_catalog.has_function_privilege(runtime.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT pg_catalog.has_function_privilege(installer.oid,'pg_catalog.pg_control_system()','EXECUTE')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(d.datacl,pg_catalog.acldefault('d',d.datdba))) a WHERE a.grantee=0)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(coalesce(ns.nspacl,pg_catalog.acldefault('n',ns.nspowner))) a WHERE a.grantee=0)
 AND pg_catalog.inet_server_addr()='127.0.0.1'::pg_catalog.inet
 AND pg_catalog.inet_server_port()=:'admission_fixture_port'::integer
 AND pg_catalog.inet_server_port() BETWEEN 1024 AND 65535
 AND pg_catalog.current_setting('server_version_num')='180006' AND NOT pg_catalog.pg_is_in_recovery()
 AND pg_catalog.current_setting('transaction_isolation')='read committed'
 AND pg_catalog.current_setting('transaction_read_only')='on'
 AND pg_catalog.current_schemas(true) OPERATOR(pg_catalog.=) ARRAY['pg_catalog','public']::pg_catalog.name[]
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity a WHERE a.datid=d.oid
   AND a.pid<>pg_catalog.pg_backend_pid() ), false)
 AS admission_runtime_session_ok
FROM pg_catalog.pg_database d
JOIN pg_catalog.pg_roles installer ON installer.oid=d.datdba
JOIN pg_catalog.pg_roles runtime ON runtime.rolname=session_user
JOIN pg_catalog.pg_roles policy ON policy.rolname='newapi_aa_policy_'||:'admission_fixture_id'
JOIN pg_catalog.pg_namespace ns ON ns.nspname='public'
WHERE d.datname=current_database()
\gset
\if :admission_runtime_session_ok
\else
\echo Refused: runtime is not the independently sealed fixture login.
SELECT 1/0;
\endif

WITH policy AS (
 SELECT c.* FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname='billing_account_admission_policies'
)
SELECT p.relkind='r' AND p.relpersistence='p' AND p.relowner=owner.oid
 AND NOT p.relrowsecurity AND NOT p.relforcerowsecurity
 AND pg_catalog.to_regclass('billing_account_admission_policies')::pg_catalog.oid=p.oid
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=p.oid OR i.inhrelid=p.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=p.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite rw WHERE rw.ev_class=p.oid)
 AND 5 = (SELECT count(*) FROM pg_catalog.pg_attribute a WHERE a.attrelid=p.oid AND a.attnum>0 AND NOT a.attisdropped)
 AND 5 = (SELECT count(*) FROM pg_catalog.pg_attribute a WHERE a.attrelid=p.oid AND a.attnum>0
  AND NOT a.attisdropped AND a.attnotnull AND a.attgenerated='' AND a.attidentity='' AND a.attacl IS NULL
  AND ((a.attname IN ('user_id','max_reserved_quota','revision') AND a.atttypid='pg_catalog.int8'::pg_catalog.regtype)
    OR (a.attname='max_pending' AND a.atttypid='pg_catalog.int4'::pg_catalog.regtype)
    OR (a.attname='enabled' AND a.atttypid='pg_catalog.bool'::pg_catalog.regtype)))
 AND 1 = (SELECT count(*) FROM pg_catalog.pg_index i JOIN pg_catalog.pg_attribute a ON a.attrelid=p.oid AND a.attname='user_id'
  WHERE i.indrelid=p.oid AND i.indisprimary AND i.indisunique AND i.indisvalid AND i.indisready AND i.indislive
  AND i.indimmediate AND i.indnatts=1 AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum AND i.indpred IS NULL AND i.indexprs IS NULL)
 AND 1 = (SELECT count(*) FROM pg_catalog.pg_attrdef d JOIN pg_catalog.pg_attribute a
  ON a.attrelid=d.adrelid AND a.attnum=d.adnum WHERE d.adrelid=p.oid
  AND a.attname='enabled' AND pg_catalog.pg_get_expr(d.adbin,d.adrelid)='false')
 AND 1 = (SELECT count(*) FROM pg_catalog.pg_attrdef d WHERE d.adrelid=p.oid)
 AND 4 = (SELECT count(*) FROM pg_catalog.pg_constraint q WHERE q.conrelid=p.oid
  AND q.contype='c' AND q.convalidated
  AND q.conname IN ('billing_aa_v1_user','billing_aa_v1_pending','billing_aa_v1_quota','billing_aa_v1_revision'))
 AND 4 = (SELECT count(*) FROM pg_catalog.pg_constraint q WHERE q.conrelid=p.oid AND q.contype='c')
 AND pg_catalog.has_table_privilege(runtime.oid,p.oid,'SELECT')
 AND NOT pg_catalog.has_table_privilege(runtime.oid,p.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT pg_catalog.has_any_column_privilege(runtime.oid,p.oid,'INSERT,UPDATE,REFERENCES')
 AND 1 = (SELECT count(*) FROM pg_catalog.aclexplode(p.relacl) a WHERE a.grantee=runtime.oid
  AND a.privilege_type='SELECT' AND NOT a.is_grantable)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(p.relacl) a WHERE a.grantee NOT IN (owner.oid,runtime.oid)
  OR (a.grantee=runtime.oid AND (a.privilege_type<>'SELECT' OR a.is_grantable)))
 AS admission_runtime_acl_ok
FROM policy p
JOIN pg_catalog.pg_roles owner ON owner.rolname='newapi_aa_policy_'||:'admission_fixture_id'
JOIN pg_catalog.pg_roles runtime ON runtime.rolname=session_user
\gset
\if :admission_runtime_acl_ok
\else
\echo Refused: policy schema, ownership or runtime ACL is not qualified.
SELECT 1/0;
\endif

SELECT (SELECT count(*) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  WHERE n.nspname='public' AND c.relname IN ('billing_finalizations','users','tokens','balance_ledger','balance_ledger_operations')
  AND c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
  AND pg_catalog.to_regclass(c.relname::pg_catalog.text)::pg_catalog.oid = c.oid
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)) = 5
 AND EXISTS (SELECT 1 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
  JOIN pg_catalog.pg_am a ON a.oid=c.relam
  WHERE i.indexrelid=pg_catalog.to_regclass('public.idx_billing_finalizations_admission_open_user_req')
  AND i.indrelid=pg_catalog.to_regclass('public.billing_finalizations') AND a.amname='btree'
  AND i.indisvalid AND i.indisready AND i.indislive AND NOT i.indisunique
  AND i.indpred IS NOT NULL AND i.indexprs IS NULL AND i.indnkeyatts=2 AND i.indnatts=6
  AND pg_catalog.regexp_replace(pg_catalog.pg_get_expr(i.indpred,i.indrelid),'[[:space:]()]','','g')
   = 'state::textCOLLATE"C"ISDISTINCTFROM''settled''::textANDstate::textCOLLATE"C"ISDISTINCTFROM''refunded''::text'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,1,true)='user_id'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,2,true)='request_id'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,3,true)='source'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,4,true)='state'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,5,true)='pre_consumed'
  AND pg_catalog.pg_get_indexdef(i.indexrelid,6,true)='source_held')
 AND NOT pg_catalog.row_security_active('public.billing_account_admission_policies'::pg_catalog.regclass)
 AND NOT EXISTS (SELECT 1 FROM public.billing_account_admission_policies)
 AS admission_empty_and_index_ok
\gset
\if :admission_empty_and_index_ok
\else
\echo Refused: actual runtime did not observe the expected empty policy and index.
SELECT 1/0;
\endif

-- Evidence for exact predicate/check comparison. These prints are not a
-- boolean acceptance for an arbitrary same-named constraint or predicate.
SELECT pg_catalog.pg_get_indexdef('public.idx_billing_finalizations_admission_open_user_req'::pg_catalog.regclass) AS installed_index_definition;
SELECT conname,pg_catalog.pg_get_constraintdef(oid) AS installed_constraint
FROM pg_catalog.pg_constraint
WHERE conrelid='public.billing_account_admission_policies'::pg_catalog.regclass
ORDER BY conname;
ROLLBACK;
\echo Read-only catalog and empty-policy witness recorded. No policy or request writer activated.
