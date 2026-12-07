-- SOURCE ONLY. The dedicated isolated-test installer applies this extension
-- after the trusted original PostgreSQL 18.6 fixture has been created and
-- checked, never to production, a restored data copy or an application DB.
-- The application runtime must never run this file. Use an independently
-- no-egress host and a trusted isolated installer with psql ON_ERROR_STOP.
-- See SCOPED-EXTERNAL-GATEWAY.md for the base artifacts which must exist first.
BEGIN;
SET LOCAL search_path TO pg_catalog, public;
SET LOCAL statement_timeout TO '5s';
SET LOCAL lock_timeout TO '1s';

DO $extension_preflight$
DECLARE
    installed_db oid;
    installer oid;
    runtime oid;
    fenced_owner oid;
    base_relations_ok boolean;
BEGIN
    IF current_database() <> 'newapi_scoped_original_qa'
       OR inet_server_addr() IS DISTINCT FROM '127.0.0.1'::inet
       OR inet_server_port() IS NULL OR inet_server_port() < 1024
       OR pg_is_in_recovery()
       OR current_setting('server_version_num') <> '180006'
       OR current_setting('max_prepared_transactions') <> '0'
       OR current_setting('fsync') <> 'on'
       OR current_setting('full_page_writes') <> 'on'
       OR current_setting('synchronous_commit') NOT IN ('on', 'remote_apply')
       OR current_user <> session_user
       OR current_schemas(true) <> ARRAY['pg_catalog', 'public']::name[]
       OR (SELECT count(*) FROM pg_stat_activity
           WHERE datname=current_database() AND backend_type='client backend') <> 1 THEN
        RAISE EXCEPTION 'scoped external fixture installer refused';
    END IF;

    SELECT d.oid, r.oid INTO STRICT installed_db, installer
    FROM pg_database d JOIN pg_roles r ON r.oid=d.datdba
    WHERE d.datname=current_database() AND r.rolname=session_user AND r.rolcanlogin
      AND NOT r.rolsuper AND NOT r.rolcreatedb AND NOT r.rolcreaterole
      AND NOT r.rolreplication AND NOT r.rolbypassrls;
    SELECT oid INTO STRICT runtime FROM pg_roles WHERE rolname='newapi_scoped_original_runtime'
      AND rolcanlogin AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole
      AND NOT rolreplication AND NOT rolbypassrls;
    SELECT c.relowner INTO STRICT fenced_owner FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    JOIN pg_roles r ON r.oid=c.relowner
    WHERE n.nspname='newapi_scoped_chat_control_v1' AND c.relname='guard'
      AND NOT r.rolcanlogin AND NOT r.rolsuper AND NOT r.rolcreatedb AND NOT r.rolcreaterole
      AND NOT r.rolreplication AND NOT r.rolbypassrls;
    IF installer=runtime OR installer=fenced_owner OR runtime=fenced_owner
       OR EXISTS (SELECT 1 FROM pg_auth_members WHERE member IN (runtime, fenced_owner)
                  OR roleid IN (runtime, fenced_owner))
       OR NOT has_schema_privilege(installer, 'public', 'CREATE')
       OR has_schema_privilege(runtime, 'public', 'CREATE')
       OR has_database_privilege(runtime, installed_db, 'CREATE,TEMPORARY')
       OR to_regclass('public.user_call_interceptions') IS NOT NULL THEN
        RAISE EXCEPTION 'scoped external fixture role or schema refused';
    END IF;

    SELECT count(*)=12 AND bool_and(c.relkind='r' AND c.relpersistence='p'
              AND c.relowner<>runtime AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
              AND NOT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid))
    INTO base_relations_ok
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname='public' AND c.relname IN (
        'users', 'tokens', 'channels', 'options', 'billing_finalizations', 'balance_ledger',
        'balance_ledger_operations', 'scoped_chat_dispatches_v1', 'scoped_chat_original_qa_manifest',
        'bonus_source_accounts', 'bonus_source_lots', 'bonus_source_states');
    IF base_relations_ok IS DISTINCT FROM true THEN
        RAISE EXCEPTION 'scoped external fixture requires trusted original base relations';
    END IF;
    IF (SELECT count(*) FROM public.scoped_chat_original_qa_manifest) <> 1
       OR NOT EXISTS (SELECT 1 FROM public.scoped_chat_original_qa_manifest
                      WHERE fixture='newapi_scoped_original_owner_v1' AND scope='empty_fixture')
       OR EXISTS (SELECT 1 FROM public.users)
       OR EXISTS (SELECT 1 FROM public.tokens)
       OR EXISTS (SELECT 1 FROM public.channels)
       OR EXISTS (SELECT 1 FROM public.options)
       OR EXISTS (SELECT 1 FROM public.billing_finalizations)
       OR EXISTS (SELECT 1 FROM public.balance_ledger)
       OR EXISTS (SELECT 1 FROM public.balance_ledger_operations)
       OR EXISTS (SELECT 1 FROM public.scoped_chat_dispatches_v1)
       OR EXISTS (SELECT 1 FROM public.bonus_source_accounts)
       OR EXISTS (SELECT 1 FROM public.bonus_source_lots)
       OR EXISTS (SELECT 1 FROM public.bonus_source_states) THEN
        RAISE EXCEPTION 'scoped external fixture base is not empty';
    END IF;
END
$extension_preflight$;

-- Match model.UserCallInterception on PostgreSQL, without any extra fixture
-- policy, triggers, rows or grants. Authentication must read the real table.
CREATE TABLE public.user_call_interceptions (
    user_id bigint PRIMARY KEY,
    enabled boolean NOT NULL,
    reply text NOT NULL,
    revision bigint NOT NULL,
    updated_at bigint NOT NULL,
    updated_by bigint NOT NULL
);
REVOKE ALL ON TABLE public.user_call_interceptions FROM PUBLIC;
GRANT SELECT ON TABLE public.user_call_interceptions TO newapi_scoped_original_runtime;

DO $extension_acl$
DECLARE
    runtime oid;
    relation oid;
BEGIN
    SELECT oid INTO STRICT runtime FROM pg_roles WHERE rolname='newapi_scoped_original_runtime';
    relation := 'public.user_call_interceptions'::regclass;
    IF NOT has_table_privilege(runtime, relation, 'SELECT')
       OR has_table_privilege(runtime, relation, 'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES,MAINTAIN')
       OR has_any_column_privilege(runtime, relation, 'INSERT,UPDATE,REFERENCES')
       OR EXISTS (SELECT 1 FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) x
                  WHERE c.oid=relation AND x.grantee<>c.relowner
                    AND (x.grantee<>runtime OR x.privilege_type<>'SELECT' OR x.is_grantable)) THEN
        RAISE EXCEPTION 'scoped external fixture interception ACL refused';
    END IF;
END
$extension_acl$;
-- Do not seed any options here. The guarded runtime Prepare inserts exactly
-- GroupConfigVersion=1 and GroupRatio={"default":1,"newapi-loopback-isolated":1}.
COMMIT;
