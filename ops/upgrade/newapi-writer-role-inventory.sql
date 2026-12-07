-- PostgreSQL 18.6 / psql. Source only. No DDL, financial rows or privilege changes.
-- See newapi-writer-role-inventory.md before execution; no production gate here.
\set ON_ERROR_STOP on
\set QUIET on
\set ECHO none
\set VERBOSITY terse
\pset pager off

BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL statement_timeout = '12s';
SET LOCAL lock_timeout = '1s';
SET LOCAL idle_in_transaction_session_timeout = '3s';
SET LOCAL transaction_timeout = '18s';
SET LOCAL work_mem = '4MB';
-- Collect live statistics in this statement, not a prior transaction cache.
SET LOCAL stats_fetch_consistency = 'none';

\if :{?writer_inventory_scope}
SELECT :'writer_inventory_scope' = 'newapi-public-pg186-catalog-only'
   AND current_setting('server_version_num') = '180006'
   AND current_setting('transaction_isolation') = 'repeatable read'
   AND current_setting('transaction_read_only') = 'on' AS writer_inventory_scope_ok
\gset
\else
\set writer_inventory_scope_ok false
\endif
\if :writer_inventory_scope_ok
\else
\echo Inventory refused: explicit PostgreSQL 18.6 public catalog scope required.
SELECT 1/0;
\endif

-- A bounded count (limit + 1) rejects instead of sampling. Even the count
-- queries and all remaining work are bounded by the transaction timeout.
WITH scope AS (
  SELECT oid FROM pg_namespace WHERE nspname = 'public'
), project_core(name) AS (VALUES
  ('users'), ('tokens'), ('options'), ('billing_finalizations'),
  ('balance_ledger'), ('balance_ledger_operations')
)
SELECT (SELECT count(*) FROM scope) = 1
  AND (SELECT count(*) FROM project_core AS k JOIN pg_class AS c
       ON c.relname = k.name AND c.relnamespace = (SELECT oid FROM scope)
       AND c.relkind IN ('r','p')) = 6
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_roles LIMIT 513) AS cap) <= 512
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_auth_members LIMIT 2049) AS cap) <= 2048
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_class
        WHERE relnamespace = (SELECT oid FROM scope)
           AND relkind IN ('r','p','v','m','f','S') LIMIT 513) AS cap) <= 512
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_proc
        WHERE pronamespace = (SELECT oid FROM scope) LIMIT 513) AS cap) <= 512
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_attribute AS a JOIN pg_class AS c
        ON a.attrelid = c.oid WHERE a.attnum > 0 AND NOT a.attisdropped
        AND a.attacl IS NOT NULL AND c.relnamespace = (SELECT oid FROM scope)
        AND c.relkind IN ('r','p','v','m','f') LIMIT 4097) AS cap) <= 4096
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_trigger AS t JOIN pg_class AS c
        ON t.tgrelid = c.oid WHERE NOT t.tgisinternal AND c.relnamespace = (SELECT oid FROM scope)
        AND c.relkind IN ('r','p','v','m','f') LIMIT 513) AS cap) <= 512
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_inherits AS i
        JOIN pg_class AS p ON i.inhparent=p.oid JOIN pg_class AS c ON i.inhrelid=c.oid
        WHERE (c.relnamespace=(SELECT oid FROM scope) OR p.relnamespace=(SELECT oid FROM scope))
        AND c.relkind IN ('r','p') AND p.relkind IN ('r','p') LIMIT 513) AS cap) <= 512
  AND (SELECT count(*) FROM (SELECT 1 FROM pg_default_acl
        WHERE defaclnamespace IN (0,(SELECT oid FROM scope))
        AND defaclobjtype IN ('r','S','f','n') LIMIT 2049) AS cap) <= 2048
 AS writer_inventory_catalog_ok
\gset
\if :writer_inventory_catalog_ok
\else
\echo Inventory refused: NewAPI schema shape is missing or a catalog limit was exceeded.
SELECT 1/0;
\endif

-- Bound the two largest expansions independently. Values over the ceiling are
-- unknown, even when superuser or a large inherited graph is the likely cause.
WITH scope AS (
  SELECT oid,nspacl FROM pg_namespace WHERE nspname='public'
), acl_lengths(n) AS (
  SELECT cardinality(nspacl) FROM scope
  UNION ALL SELECT cardinality(datacl) FROM pg_database WHERE datname=current_database()
  UNION ALL SELECT cardinality(relacl) FROM pg_class
    WHERE relnamespace=(SELECT oid FROM scope) AND relkind IN ('r','p','v','m','f','S')
  UNION ALL SELECT cardinality(proacl) FROM pg_proc WHERE pronamespace=(SELECT oid FROM scope)
  UNION ALL SELECT cardinality(a.attacl) FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
    WHERE a.attnum>0 AND NOT a.attisdropped AND c.relnamespace=(SELECT oid FROM scope)
    AND c.relkind IN ('r','p','v','m','f') AND a.attacl IS NOT NULL
  UNION ALL SELECT cardinality(defaclacl) FROM pg_default_acl
    WHERE defaclnamespace IN (0,(SELECT oid FROM scope)) AND defaclobjtype IN ('r','S','f','n')
)
SELECT (SELECT count(*) FROM pg_roles r
  WHERE r.rolname IN (session_user,current_user) OR pg_has_role(session_user,r.oid,'SET')) <= 32
  AND (SELECT coalesce(sum(n),0) FROM acl_lengths) <= 4096 AS writer_inventory_expansion_ok
\gset
\if :writer_inventory_expansion_ok
\else
\echo Inventory refused: effective session identity or explicit grant limit was exceeded.
SELECT 1/0;
\endif

WITH
scope AS MATERIALIZED (SELECT oid, nspowner, nspacl FROM pg_namespace WHERE nspname='public'),
db AS MATERIALIZED (SELECT oid, datdba, datacl FROM pg_database WHERE datname=current_database()),
principal AS MATERIALIZED (
  SELECT (SELECT oid FROM pg_roles WHERE rolname=session_user) AS login_oid,
         (SELECT oid FROM pg_roles WHERE rolname=current_user) AS current_oid
),
roles AS MATERIALIZED (
  SELECT oid, rolname, 'role_' || row_number() OVER (ORDER BY oid) AS alias,
    rolsuper, rolcreaterole, rolcreatedb, rolreplication, rolbypassrls, rolcanlogin,
    CASE WHEN rolname IN ('pg_database_owner','pg_read_all_data','pg_write_all_data',
      'pg_maintain','pg_signal_backend','pg_read_server_files','pg_write_server_files',
      'pg_execute_server_program','pg_create_subscription') THEN rolname::text END AS builtin
  FROM pg_roles
),
-- Live views are not MVCC authorization. Limit+1 detects incomplete evidence
-- and never lets a clipped list become an observation of zero outstanding work.
retirement_visibility AS MATERIALIZED (
  SELECT pg_has_role('pg_read_all_stats','USAGE') AS full_stats, NOT pg_is_in_recovery() AS is_primary
),
retirement_backends AS MATERIALIZED (
  SELECT a.usesysid AS login_oid, (a.backend_type='client backend') IS TRUE AS is_client
  FROM pg_stat_activity a CROSS JOIN db d CROSS JOIN retirement_visibility v
  WHERE v.is_primary AND v.full_stats AND a.datid=d.oid AND a.pid<>pg_backend_pid()
  LIMIT 513
),
retirement_prepared AS MATERIALIZED (
  SELECT x.owner AS owner_name FROM pg_prepared_xacts x CROSS JOIN retirement_visibility v
  WHERE v.is_primary AND v.full_stats AND x.database=current_database()
  LIMIT 513
),
retirement_backend_counts AS MATERIALIZED (
  SELECT r.alias AS role_alias, count(*) AS backends,
    count(*) FILTER (WHERE a.is_client) AS clients
  FROM retirement_backends a LEFT JOIN roles r ON r.oid=a.login_oid
  GROUP BY r.alias
),
retirement_prepared_counts AS MATERIALIZED (
  SELECT r.alias AS role_alias, count(*) AS prepared
  FROM retirement_prepared x LEFT JOIN roles r ON r.rolname=x.owner_name
  GROUP BY r.alias
),
retirement_totals AS MATERIALIZED (
  SELECT (SELECT count(*) FROM retirement_backends) AS backends,
    (SELECT count(*) FROM retirement_prepared) AS prepared,
    coalesce((SELECT backends FROM retirement_backend_counts WHERE role_alias IS NULL),0) AS unattributed_backends,
    coalesce((SELECT prepared FROM retirement_prepared_counts WHERE role_alias IS NULL),0) AS unattributed_prepared
),
retirement_detail AS MATERIALIZED (
  SELECT CASE WHEN NOT v.is_primary THEN 'unknown_not_primary'
       WHEN NOT v.full_stats THEN 'unknown_insufficient_statistics_visibility'
       WHEN t.backends>512 OR t.prepared>512 THEN 'unknown_over_bound'
       WHEN t.unattributed_backends>0 OR t.unattributed_prepared>0 THEN 'unknown_unattributed_identity'
       ELSE 'observed_not_writer_exclusion' END AS status,
    v.is_primary AND v.full_stats AND t.backends<=512 AND t.prepared<=512 AS complete,
    t.backends, t.prepared, t.unattributed_backends, t.unattributed_prepared
  FROM retirement_totals t CROSS JOIN retirement_visibility v
),
reach AS MATERIALIZED (
  SELECT r.*,
    pg_has_role(p.login_oid,r.oid,'MEMBER') AS login_member,
    pg_has_role(p.current_oid,r.oid,'MEMBER') AS current_member,
    pg_has_role(p.login_oid,r.oid,'SET') AS login_can_set,
    pg_has_role(p.login_oid,r.oid,'USAGE') AS login_inherits,
    pg_has_role(p.current_oid,r.oid,'USAGE') AS current_inherits,
    r.oid=p.login_oid AS login_identity,
    r.oid=p.current_oid AS current_identity
  FROM roles r CROSS JOIN principal p
),
actors AS MATERIALIZED (
  SELECT * FROM reach WHERE login_can_set OR login_identity OR current_identity
),
relations AS MATERIALIZED (
  SELECT c.oid,c.relowner,c.relacl,c.relkind,c.relrowsecurity,c.relforcerowsecurity,
    'relation_' || row_number() OVER (ORDER BY c.oid) AS alias,
    CASE WHEN c.relname IN ('users','tokens','options','billing_finalizations',
      'balance_ledger','balance_ledger_operations','logs','quota_data',
      'billing_lane_grants_v1','billing_lane_settlement_events_v1',
      'billing_lane_cancellation_events_v1','billing_projection_events')
      THEN c.relname::text END AS core_label
  FROM pg_class c JOIN scope s ON s.oid=c.relnamespace
  WHERE c.relkind IN ('r','p','v','m','f','S')
),
routines AS MATERIALIZED (
  SELECT p.oid,p.proowner,p.proacl,p.prokind,p.prosecdef,
    EXISTS (SELECT 1 FROM unnest(p.proconfig) AS settings(entry)
            WHERE entry LIKE 'search_path=%') AS has_fixed_search_path_setting,
    'routine_' || row_number() OVER (ORDER BY p.oid) AS alias
  FROM pg_proc p JOIN scope s ON s.oid=p.pronamespace
),
defaults AS MATERIALIZED (
  SELECT d.oid,d.defaclrole,d.defaclobjtype,d.defaclacl,d.defaclnamespace=0 AS global_default,
    'default_' || row_number() OVER (ORDER BY d.oid) AS alias
  FROM pg_default_acl d CROSS JOIN scope s
  WHERE d.defaclnamespace IN (0,s.oid) AND d.defaclobjtype IN ('r','S','f','n')
),
object_acls AS MATERIALIZED (
  SELECT 'schema'::text AS kind,'public'::text AS object,
    coalesce(nspacl,acldefault('n',nspowner)) AS acl,nspacl IS NULL AS hardwired FROM scope
  UNION ALL SELECT 'database','current_database',coalesce(datacl,acldefault('d',datdba)),
    datacl IS NULL FROM db
  UNION ALL SELECT 'relation',alias,
    coalesce(relacl,acldefault(CASE WHEN relkind='S' THEN 's'::"char" ELSE 'r'::"char" END,relowner)),
    relacl IS NULL FROM relations
  UNION ALL SELECT 'routine',alias,coalesce(proacl,acldefault('f',proowner)),proacl IS NULL FROM routines
  UNION ALL SELECT 'column',r.alias || ':column_' || a.attnum,a.attacl,false
    FROM pg_attribute a JOIN relations r ON r.oid=a.attrelid
    WHERE r.relkind <> 'S' AND a.attnum>0 AND NOT a.attisdropped AND a.attacl IS NOT NULL
  UNION ALL SELECT 'future_object_default',alias,defaclacl,false FROM defaults
),
acl_entries AS MATERIALIZED (
  SELECT obj.kind,obj.object,obj.hardwired,e.grantor,e.grantee,e.privilege_type,e.is_grantable
  FROM object_acls obj CROSS JOIN LATERAL aclexplode(obj.acl) e
),
-- Authority is evaluated for every original/current/legally SET-able identity
-- (including privileges it inherits after SET), not solely direct member ACLs.
actor_scope AS MATERIALIZED (
  SELECT a.oid, a.alias, s.oid AS schema_oid,
    has_schema_privilege(a.oid,s.oid,'USAGE') AS schema_usage,
    has_schema_privilege(a.oid,s.oid,'CREATE') AS schema_create,
    has_database_privilege(a.oid,d.oid,'CONNECT') AS database_connect,
    has_database_privilege(a.oid,d.oid,'CREATE') AS database_create,
    has_database_privilege(a.oid,d.oid,'TEMPORARY') AS database_temporary,
    pg_has_role(a.oid,s.nspowner,'USAGE') AS schema_owner_path,
    pg_has_role(a.oid,d.datdba,'USAGE') AS database_owner_path
  FROM actors a CROSS JOIN scope s CROSS JOIN db d
),
relation_authority AS MATERIALIZED (
  SELECT a.alias AS actor,r.alias AS target,
    pg_has_role(a.oid,r.relowner,'USAGE') AS owner_path,
    a.schema_usage,
    CASE WHEN r.relkind='S' THEN false ELSE
      has_table_privilege(a.oid,r.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,MAINTAIN')
      OR has_any_column_privilege(a.oid,r.oid,'INSERT,UPDATE') END AS relation_mutation_acl,
    CASE WHEN r.relkind='S' THEN
      has_sequence_privilege(a.oid,r.oid,'USAGE,UPDATE') ELSE false END AS sequence_mutation_acl
  FROM actor_scope a CROSS JOIN relations r
),
routine_authority AS MATERIALIZED (
  SELECT a.alias AS actor,f.alias AS target,a.schema_usage,
    pg_has_role(a.oid,f.proowner,'USAGE') AS owner_path,
    has_function_privilege(a.oid,f.oid,'EXECUTE') AS execute_acl,
    f.prosecdef AS security_definer
  FROM actor_scope a CROSS JOIN routines f
),
edges AS MATERIALIZED (
  SELECT e.member,e.roleid,e.grantor,e.inherit_option,e.set_option,e.admin_option
  FROM pg_auth_members e JOIN reach m ON m.oid=e.member
  WHERE m.login_member OR m.current_member OR m.login_can_set OR m.login_identity OR m.current_identity
),
-- Membership ADMIN enables delegation. Owners can change grants even where
-- they currently lack a direct mutation ACL. Keep these paths separate.
tracked_roles AS MATERIALIZED (
  SELECT r.*
  FROM reach r
  WHERE r.login_member OR r.current_member OR r.login_can_set OR r.login_inherits
    OR r.current_inherits OR r.login_identity OR r.current_identity
    OR EXISTS (SELECT 1 FROM scope WHERE nspowner=r.oid)
    OR EXISTS (SELECT 1 FROM db WHERE datdba=r.oid)
    OR EXISTS (SELECT 1 FROM relations WHERE relowner=r.oid)
    OR EXISTS (SELECT 1 FROM routines WHERE proowner=r.oid)
    OR EXISTS (SELECT 1 FROM defaults WHERE defaclrole=r.oid)
    OR EXISTS (SELECT 1 FROM acl_entries WHERE grantor=r.oid OR grantee=r.oid)
    OR EXISTS (SELECT 1 FROM edges WHERE member=r.oid OR roleid=r.oid OR grantor=r.oid)
    -- Retirement may observe a login/2PC owner with no other tracked
    -- relationship. Its alias must exist in the top-level dictionary too.
    -- Do not expand the dictionary from a clipped or unavailable sample.
    OR ((SELECT complete FROM retirement_detail) AND (
      EXISTS (SELECT 1 FROM retirement_backend_counts a WHERE a.role_alias=r.alias)
      OR EXISTS (SELECT 1 FROM retirement_prepared_counts x WHERE x.role_alias=r.alias)
    ))
)
SELECT jsonb_build_object(
  'format','newapi-public-writer-role-inventory-v2',
  'scope','public',
  'postgresql_version','18.6',
  'disposition','catalog_only_not_a_fence',
  'connection',jsonb_build_object(
    'session_role',(SELECT alias FROM reach WHERE login_identity),
    'current_role',(SELECT alias FROM reach WHERE current_identity),
    'database_owner',(SELECT r.alias FROM db d JOIN roles r ON r.oid=d.datdba),
    'schema_owner',(SELECT r.alias FROM scope s JOIN roles r ON r.oid=s.nspowner)
  ),
  'roles',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'role',alias,'builtin',builtin,'login',rolcanlogin,'superuser',rolsuper,
    'create_role',rolcreaterole,'create_database',rolcreatedb,
    'replication',rolreplication,'bypass_rls',rolbypassrls,
    'login_member',login_member,'current_member',current_member,
    'login_can_set',login_can_set,'login_inherits',login_inherits,'current_inherits',current_inherits
  ) ORDER BY oid) FROM tracked_roles),'[]'::jsonb),
  'membership_edges',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'member',m.alias,'granted_role',r.alias,'grantor',g.alias,'inherit',e.inherit_option,
    'set',e.set_option,'admin',e.admin_option
  ) ORDER BY e.member,e.roleid,e.grantor)
    FROM edges e JOIN roles m ON m.oid=e.member
    JOIN roles r ON r.oid=e.roleid JOIN roles g ON g.oid=e.grantor),'[]'::jsonb),
  'database_and_schema_authority',coalesce((SELECT jsonb_agg(to_jsonb(a)-'oid'-'schema_oid' ORDER BY a.alias)
    FROM actor_scope a),'[]'::jsonb),
  'relations',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'object',t.alias,'core_label',t.core_label,'kind',t.relkind,'owner',r.alias,
    'rls',t.relrowsecurity,'force_rls',t.relforcerowsecurity
  ) ORDER BY t.oid) FROM relations t JOIN roles r ON r.oid=t.relowner),'[]'::jsonb),
  'routines',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'object',f.alias,'kind',f.prokind,'owner',r.alias,'security_definer',f.prosecdef,
    'search_path_setting_present',f.has_fixed_search_path_setting
  ) ORDER BY f.oid) FROM routines f JOIN roles r ON r.oid=f.proowner),'[]'::jsonb),
  'inheritance_outside_scope', (SELECT count(*) FROM pg_inherits i
    JOIN pg_class p ON p.oid=i.inhparent JOIN pg_class c ON c.oid=i.inhrelid CROSS JOIN scope s
    WHERE ((p.relnamespace=s.oid) <> (c.relnamespace=s.oid))
    AND p.relkind IN ('r','p') AND c.relkind IN ('r','p')),
  'trigger_routines',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'relation',r.alias,'routine',f.alias,'routine_in_scope',f.oid IS NOT NULL,
    'catalog_enabled_mode',t.tgenabled
  ) ORDER BY t.oid) FROM pg_trigger t JOIN relations r ON r.oid=t.tgrelid
    LEFT JOIN routines f ON f.oid=t.tgfoid WHERE NOT t.tgisinternal),'[]'::jsonb),
  'explicit_default_objects',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'default',d.alias,'creator',r.alias,'object_kind',d.defaclobjtype,
    'scope',CASE WHEN d.global_default THEN 'global' ELSE 'public' END
  ) ORDER BY d.oid) FROM defaults d JOIN roles r ON r.oid=d.defaclrole),'[]'::jsonb),
  'acl_grants_including_public',coalesce((SELECT jsonb_agg(jsonb_build_object(
    'kind',e.kind,'object',e.object,'grantor',g.alias,'grantee',
    CASE WHEN e.grantee=0 THEN 'PUBLIC' ELSE r.alias END,'privilege',e.privilege_type,
    'grantable',e.is_grantable,'hardwired',e.hardwired
  ) ORDER BY e.kind,e.object,e.grantor,e.grantee,e.privilege_type,e.is_grantable)
    FROM acl_entries e JOIN roles g ON g.oid=e.grantor LEFT JOIN roles r ON r.oid=e.grantee),'[]'::jsonb),
  'relation_authority_findings',coalesce((SELECT jsonb_agg(to_jsonb(r) ORDER BY r.actor,r.target)
    FROM relation_authority r WHERE owner_path OR relation_mutation_acl OR sequence_mutation_acl),'[]'::jsonb),
  'routine_authority_findings',coalesce((SELECT jsonb_agg(to_jsonb(f) ORDER BY f.actor,f.target)
    FROM routine_authority f WHERE owner_path OR execute_acl),'[]'::jsonb),
  'scoped_direct_privilege_result',CASE
    WHEN EXISTS (SELECT 1 FROM actor_scope WHERE schema_create OR database_create OR schema_owner_path OR database_owner_path)
      OR EXISTS (SELECT 1 FROM relation_authority WHERE owner_path OR relation_mutation_acl OR sequence_mutation_acl)
      OR EXISTS (SELECT 1 FROM routine_authority WHERE owner_path OR (security_definer AND execute_acl))
      OR EXISTS (SELECT 1 FROM actors WHERE rolsuper OR rolcreaterole OR rolreplication OR rolbypassrls OR rolcreatedb)
      OR EXISTS (SELECT 1 FROM actors a JOIN roles b ON b.builtin IS NOT NULL
          AND pg_has_role(a.oid,b.oid,'USAGE'))
      OR EXISTS (SELECT 1 FROM reach WHERE pg_has_role((SELECT login_oid FROM principal),oid,'MEMBER WITH ADMIN OPTION')
          OR pg_has_role((SELECT current_oid FROM principal),oid,'MEMBER WITH ADMIN OPTION'))
      THEN 'direct_authority_or_potential_elevation_observed'
      ELSE 'no_scoped_direct_authority_observed_only'
    END,
  'writer_retirement_observation', (
    SELECT jsonb_build_object(
      'status',s.status,
      'scope','current_database_all_other_backends_and_prepared_transactions',
      'observed_at',statement_timestamp(),
      'max_prepared_transactions',current_setting('max_prepared_transactions')::integer,
      'totals',CASE WHEN s.complete THEN jsonb_build_object(
        'backends',s.backends,'prepared',s.prepared,
        'unattributed_backends',s.unattributed_backends,'unattributed_prepared',s.unattributed_prepared
      ) END,
      'role_counts',CASE WHEN s.complete THEN (
        SELECT coalesce(jsonb_agg(jsonb_build_object(
          'role',r.alias,'backends',coalesce(a.backends,0),'client_backends',coalesce(a.clients,0),
          'prepared',coalesce(p.prepared,0)
        ) ORDER BY r.oid),'[]'::jsonb)
        FROM roles r LEFT JOIN retirement_backend_counts a ON a.role_alias=r.alias
          LEFT JOIN retirement_prepared_counts p ON p.role_alias=r.alias
        WHERE a.role_alias IS NOT NULL OR p.role_alias IS NOT NULL
      ) END
    ) FROM retirement_detail s
  ),
  'overall_writer_exclusion','unknown_requires_external_and_indirect_path_review'
)::text AS writer_inventory_json
\gset

COMMIT;
\echo :writer_inventory_json
