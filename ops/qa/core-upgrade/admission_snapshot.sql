BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='8s';
SELECT json_build_object(
 'system_identifier',(SELECT system_identifier::text FROM pg_control_system()),
 'database_oid',(SELECT oid::bigint FROM pg_database WHERE datname=current_database()),
 'policies',(SELECT json_agg(p) FROM (SELECT user_id,enabled,max_pending,max_reserved_quota,revision FROM public.billing_account_admission_policies ORDER BY user_id)p),
 'epoch',(SELECT row_to_json(e) FROM (SELECT w.singleton,w.phase,w.generation,w.login_oid::bigint,w.candidate_sha256,w.retired_login_ids,
   c.relowner::bigint AS owner_oid FROM newapi_account_admission_control_v1.writer_epoch w
   CROSS JOIN pg_class c WHERE c.oid='newapi_account_admission_control_v1.writer_epoch'::regclass)e),
 'runtime',(SELECT row_to_json(r) FROM (SELECT oid::bigint,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolbypassrls,rolreplication
   FROM pg_roles WHERE rolname='newapi_core_runtime')r),
 'retired',(SELECT json_agg(r) FROM (SELECT oid::bigint,rolcanlogin,rolsuper,rolcreatedb,rolcreaterole,rolbypassrls,rolreplication
   FROM pg_roles WHERE rolname='newapi_legacy_runtime' ORDER BY oid)r)
);
COMMIT;
