"""Fixed, future PG18.6 seal SQL source. No runner or live authority imports.

The sibling owned-child adapter must pin each connection and use these plans;
imports alone cannot mutate a database. Do not execute on existing databases.
"""
from __future__ import annotations

from dataclasses import dataclass, field
import json
import re


BOOTSTRAP = "newapi_scoped_original_bootstrap"
INSTALLER = "newapi_scoped_original_installer"
CONTROL = "newapi_scoped_original_control"
RUNTIME = "newapi_scoped_original_runtime"
DATABASE = "newapi_scoped_original_qa"
SCHEMA = "newapi_scoped_chat_control_v1"
PORT = 56565
GUARD_SHA256 = "81950b0d28ae67c3f127d4c287535db5ebf63f60b82e229774af0548d664994e"


class Refused(ValueError):
    """Fixed reasons only; no caller data or credentials in errors."""


@dataclass(frozen=True)
class Statement:
    sql: str = field(repr=False)
    params: tuple = field(default_factory=tuple, repr=False)


def require(valid, reason):
    if not valid:
        raise Refused(reason)


def hex_secret(value):
    return type(value) is str and re.fullmatch(r"[0-9a-f]{64}", value) is not None and value != "0" * 64


def valid_oid(value):
    return type(value) is int and 0 < value < 2**32


ROLE_DDL = (
    Statement(f"CREATE ROLE {INSTALLER} NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT"),
    Statement(f"CREATE ROLE {CONTROL} NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT"),
    Statement(f"CREATE ROLE {RUNTIME} NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT"),
)
# CREATE DATABASE is a separate autocommit step, not in ROLE_DDL's transaction.
CREATE_DB = Statement(f"CREATE DATABASE {DATABASE} WITH OWNER {INSTALLER} TEMPLATE template0 ENCODING 'UTF8' LC_COLLATE 'C' LC_CTYPE 'C'")
GUARD_TABLE = Statement(f"""CREATE TABLE {SCHEMA}.guard (
 singleton boolean PRIMARY KEY CHECK (singleton),
 login_oid oid NOT NULL,
 generation bigint NOT NULL CHECK (generation > 0),
 nonce text NOT NULL CHECK (nonce ~ '^[0-9a-f]{{64}}$')
)""")


def guard_insert(login_oid, nonce):
    require(valid_oid(login_oid) and hex_secret(nonce), "invalid live guard identity")
    return Statement(f"INSERT INTO {SCHEMA}.guard(singleton, login_oid, generation, nonce) VALUES (TRUE, $1::pg_catalog.oid, 1, $2::pg_catalog.text)",
                     (str(login_oid), nonce))


# Disconnect the only bootstrap session immediately after committed readback.
# Never grant any other actor authority to acquire this session later.
BOOTSTRAP_SEAL = Statement(f"ALTER ROLE {BOOTSTRAP} NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD NULL")

_SESSION = (
    Statement("SET LOCAL search_path = pg_catalog, public"),
    Statement("SET LOCAL statement_timeout = '3000ms'"),
    Statement("SET LOCAL lock_timeout = '1000ms'"),
    Statement("SET LOCAL idle_in_transaction_session_timeout = '8000ms'"),
)

# A true bind (psql 18 extended protocol), not an interpolated psql variable.
# Suppress SELECT set_config values and never return the query script as evidence.
def _binding(name, value, decode=False):
    require(name in ("system_id", "runtime_oid", "guard_body", "runtime_password"), "unknown session binding")
    expr = "pg_catalog.convert_from(pg_catalog.decode($1, 'hex'), 'UTF8')" if decode else "$1"
    return Statement(f"SELECT pg_catalog.set_config('qa.{name}', {expr}, true) AS bound", (value,))


def _assert(condition, label):
    require(re.fullmatch(r"[a-z_]+", label) is not None, "invalid assertion label")
    return Statement(f"DO $qa_check$ BEGIN IF ({condition}) IS DISTINCT FROM TRUE THEN "
                     f"RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='{label}'; END IF; END $qa_check$")


def _system_identity(system_id):
    require(type(system_id) is str and re.fullmatch(r"[1-9][0-9]{0,19}", system_id) is not None
            and int(system_id) < 2**64, "invalid owned system id")
    return _binding("system_id", system_id)


def _preflight(database):
    require(database in ("postgres", DATABASE), "unknown provision phase database")
    return _assert(f"""
      pg_catalog.current_database() = '{database}'
      AND session_user = '{BOOTSTRAP}' AND current_user = '{BOOTSTRAP}'
      AND pg_catalog.inet_server_addr() = '127.0.0.1'::pg_catalog.inet
      AND pg_catalog.inet_server_port() = {PORT}
      AND (SELECT system_identifier::pg_catalog.text = pg_catalog.current_setting('qa.system_id')
           FROM pg_catalog.pg_control_system())
      AND pg_catalog.current_setting('server_version_num') = '180006'
      AND pg_catalog.current_setting('fsync') = 'on'
      AND pg_catalog.current_setting('full_page_writes') = 'on'
      AND pg_catalog.current_setting('synchronous_commit') = 'on'
      AND pg_catalog.current_setting('max_prepared_transactions') = '0'
      AND NOT pg_catalog.pg_is_in_recovery()
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_prepared_xacts)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity
                      WHERE backend_type = 'client backend' AND pid <> pg_catalog.pg_backend_pid())
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_extension WHERE extname <> 'plpgsql')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_foreign_server)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_foreign_data_wrapper)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_event_trigger)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_default_acl)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_tablespace WHERE spcname NOT IN ('pg_default', 'pg_global'))
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n
                      ON n.oid=p.pronamespace WHERE n.nspname='public')
    """, "owned_pg_preflight_refused")


def provision_roles(system_id):
    """Maintenance DB transaction; CREATE_DB is emitted separately on same psql session."""
    empty = _assert(f"""
      NOT EXISTS (SELECT 1 FROM pg_catalog.pg_database WHERE datname='{DATABASE}')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                      WHERE rolname IN ('{INSTALLER}', '{CONTROL}', '{RUNTIME}'))
    """, "owned_roles_or_database_already_exist")
    return (Statement("BEGIN"), *_SESSION, _system_identity(system_id),
            _preflight("postgres"), empty, *ROLE_DDL, Statement("COMMIT"), CREATE_DB)


_CREATE_GUARD = Statement(f"""
DO $qa_guard$
BEGIN
  EXECUTE pg_catalog.format(
    'CREATE FUNCTION {SCHEMA}.require_writer(p_generation pg_catalog.int8, p_nonce pg_catalog.text)
     RETURNS TABLE(system_identifier pg_catalog.text, database_oid pg_catalog.oid, login_oid pg_catalog.oid, generation pg_catalog.int8)
     LANGUAGE plpgsql VOLATILE PARALLEL UNSAFE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS %L',
    pg_catalog.current_setting('qa.guard_body')
  );
END $qa_guard$
""".strip())
_PASSWORD = Statement(f"""
DO $qa_password$
BEGIN
  EXECUTE pg_catalog.format('ALTER ROLE {RUNTIME} LOGIN PASSWORD %L',
                           pg_catalog.current_setting('qa.runtime_password'));
END $qa_password$
""".strip())

MARKER = (
    Statement("""CREATE TABLE public.scoped_chat_original_qa_manifest (
 fixture text PRIMARY KEY CHECK (fixture = 'newapi_scoped_original_owner_v1'),
 scope text NOT NULL CHECK (scope = 'empty_fixture')
)"""),
    Statement("""INSERT INTO public.scoped_chat_original_qa_manifest(fixture,scope)
VALUES ('newapi_scoped_original_owner_v1','empty_fixture')"""),
)
_SEQUENCE_TABLES = ("users", "tokens", "channels", "balance_ledger_operations", "balance_ledger")
_SEQUENCE_PASSIVE = "bonus_source_lots"
_TABLES = (
    "users", "tokens", "channels", "options", "billing_finalizations",
    "balance_ledger_operations", "balance_ledger", "bonus_source_lots",
    "bonus_source_states", "bonus_source_accounts", "scoped_chat_dispatches_v1",
    "scoped_chat_original_qa_manifest", "user_call_interceptions",
)
# Mirrored exact least-privilege contract. Do not accept a broader ACL even if
# a caller can render matching GRANT text; an independent reviewer compares
# this with the source provisioner and the underlying production statements.
_EXPECTED_ACL = {
    "users": ("*", "quota quota_paid quota_bonus quota_reward used_quota request_count"),
    "tokens": ("*", "remain_quota used_quota accessed_time"),
    "channels": ("*", "used_quota"),
    "options": ("key value", "qa_row_lock"),
    "billing_finalizations": ("*", "user_id source token_id token_fingerprint source_held token_held pre_consumed paid bonus reward subscription_id subscription_period state actual_quota settlement_recovery settlement_log_retry_at task_id task_public_id attempts first_error_code first_error_class last_error_code last_error_class first_failed_at last_attempt_at next_retry_at escalated_at created_at updated_at"),
    "balance_ledger_operations": ("*", "id"),
    "balance_ledger": ("*", "id"),
    "scoped_chat_dispatches_v1": ("*", "attempt_id owner_digest token_revision user_revision user_auth_version quote_json quote_digest outbound_digest target_digest recovery_json state response_digest prompt_tokens completion_tokens total_tokens actual_quota rounded_quota review_reason"),
    "bonus_source_accounts": ("*", ""),
    "bonus_source_lots": ("", ""),
    "bonus_source_states": ("", ""),
    "scoped_chat_original_qa_manifest": ("", ""),
    "user_call_interceptions": ("", ""),
}


def _text_array(names):
    require(all(type(name) is str and re.fullmatch(r"[a-z_][a-z_0-9]*", name) for name in names), "invalid fixed identifier")
    return "ARRAY[" + ",".join("'" + name + "'" for name in names) + "]::pg_catalog.text[]"


_SEQ_GRANTS = Statement(f"""
DO $qa_seq$
DECLARE t text; obj oid;
BEGIN
  FOREACH t IN ARRAY {_text_array((*_SEQUENCE_TABLES, _SEQUENCE_PASSIVE))}
  LOOP
    obj := pg_catalog.pg_get_serial_sequence('public.' || t, 'id')::pg_catalog.regclass;
    IF obj IS NULL OR NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_class q JOIN pg_catalog.pg_namespace n ON n.oid=q.relnamespace
        JOIN pg_catalog.pg_depend d ON d.classid='pg_catalog.pg_class'::pg_catalog.regclass
         AND d.objid=q.oid AND d.objsubid=0 AND d.refclassid='pg_catalog.pg_class'::pg_catalog.regclass
         AND d.refobjid=pg_catalog.to_regclass('public.' || t) AND d.deptype='a'
        JOIN pg_catalog.pg_attribute a ON a.attrelid=d.refobjid AND a.attnum=d.refobjsubid AND a.attname='id'
        WHERE q.oid=obj AND q.relkind='S' AND q.relpersistence='p' AND n.nspname='public'
          AND q.relowner=(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{INSTALLER}')
    ) THEN RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='owned_serial_dependency_refused'; END IF;
    EXECUTE pg_catalog.format('REVOKE ALL ON SEQUENCE %s FROM PUBLIC', obj::pg_catalog.regclass);
    IF t <> '{_SEQUENCE_PASSIVE}' THEN
      EXECUTE pg_catalog.format('GRANT USAGE ON SEQUENCE %s TO {RUNTIME}', obj::pg_catalog.regclass);
    END IF;
  END LOOP;
END $qa_seq$
""".strip())


def schema_transaction(system_id, login_oid, nonce, runtime_password,
                       approved_artifact, validated_acl, grant_source):
    """Future adapter must pass output of exact pinned provision.validate_artifact.

    This function is only the fixed SQL-plan half, not an authority gate. It
    cannot decide OCI, live process, control-file or immutable-input provenance.
    Never call it with caller JSON or run a plan on an arbitrary connection.
    """
    from hashlib import sha256
    require(valid_oid(login_oid) and hex_secret(nonce) and hex_secret(runtime_password)
            and nonce != runtime_password, "invalid fresh runtime credentials")
    require(approved_artifact["guard_prosrc_sha256"] == GUARD_SHA256
            and sha256(approved_artifact["guard_prosrc"].encode()).hexdigest() == GUARD_SHA256,
            "guard source pin")
    require(set(validated_acl) == set(_TABLES), "fixed ACL table set")
    roles = _assert(f"""
      (SELECT count(*)=3 AND bool_and(NOT (rolsuper OR rolcanlogin OR rolcreatedb OR rolcreaterole
        OR rolreplication OR rolbypassrls OR rolinherit))
       FROM pg_catalog.pg_roles WHERE rolname IN ('{INSTALLER}', '{CONTROL}', '{RUNTIME}'))
      AND NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r
        ON r.oid=m.member OR r.oid=m.roleid WHERE r.rolname IN ('{INSTALLER}', '{CONTROL}', '{RUNTIME}'))
      AND (SELECT oid=pg_catalog.current_setting('qa.runtime_oid')::pg_catalog.oid
           FROM pg_catalog.pg_roles WHERE rolname='{RUNTIME}')
      AND (SELECT datdba=(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{INSTALLER}')
           FROM pg_catalog.pg_database WHERE datname='{DATABASE}')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n
                      ON n.oid=c.relnamespace WHERE n.nspname='public')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='{SCHEMA}')
    """, "new_fixture_role_or_schema_refused")
    # The OID is first read from the owned cluster after role creation and then
    # pinned again inside the mutation transaction, not inferred from creation.
    pin_login = _binding("runtime_oid", str(login_oid))
    ddl = [Statement(s) for entry in approved_artifact["base"] for s in entry["ddl"]]
    ddl.extend((Statement(approved_artifact["options_row_lock_ddl"]),
                Statement(approved_artifact["dispatch_ddl_source"])))
    ddl.extend(Statement(s) for s in approved_artifact["external_only_extension"]["ddl"])
    public_revokes = tuple(Statement(f"REVOKE ALL ON TABLE public.{name} FROM PUBLIC") for name in _TABLES)
    # The expected ACL source is calculated from labels/allowlists, never from
    # persistent options, caller-supplied SQL or arbitrary table names.
    require(tuple(grant_source) == _acl_grants(validated_acl), "runtime grant source mismatch")
    return (
        Statement("BEGIN"), *_SESSION, _system_identity(system_id), _preflight(DATABASE), pin_login, roles,
        Statement(f"SET LOCAL ROLE {INSTALLER}"),
        Statement(f"REVOKE ALL ON DATABASE {DATABASE} FROM PUBLIC"),
        Statement("REVOKE ALL ON SCHEMA public FROM PUBLIC"),
        Statement(f"GRANT CONNECT ON DATABASE {DATABASE} TO {RUNTIME}"),
        Statement(f"GRANT USAGE ON SCHEMA public TO {RUNTIME}"),
        *ddl, *MARKER, *public_revokes, *map(Statement, grant_source), _SEQ_GRANTS,
        Statement("RESET ROLE"),
        Statement(f"CREATE SCHEMA {SCHEMA} AUTHORIZATION {CONTROL}"),
        Statement("REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC"),
        Statement(f"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO {CONTROL}"),
        _binding("guard_body", approved_artifact["guard_prosrc"].encode().hex(), decode=True),
        Statement(f"SET LOCAL ROLE {CONTROL}"), GUARD_TABLE, guard_insert(login_oid, nonce), _CREATE_GUARD,
        Statement(f"REVOKE ALL ON SCHEMA {SCHEMA} FROM PUBLIC"),
        Statement(f"REVOKE ALL ON TABLE {SCHEMA}.guard FROM PUBLIC"),
        Statement(f"REVOKE ALL ON FUNCTION {SCHEMA}.require_writer(pg_catalog.int8,pg_catalog.text) FROM PUBLIC"),
        Statement(f"GRANT USAGE ON SCHEMA {SCHEMA} TO {RUNTIME}"),
        Statement(f"GRANT EXECUTE ON FUNCTION {SCHEMA}.require_writer(pg_catalog.int8,pg_catalog.text) TO {RUNTIME}"),
        Statement("RESET ROLE"),
        _binding("runtime_password", runtime_password), _PASSWORD,
        _catalog_acl_assertion(validated_acl),
        _guard_catalog_assertion(),
        _empty_assertion(),
        Statement("COMMIT"),
    )


def _acl_grants(acl):
    result = []
    for relation, rule in acl.items():
        require(relation in _TABLES and rule["select"] is True, "fixed runtime table identity")
        insert, update = _EXPECTED_ACL[relation]
        require(rule["insert"] == ("*" if insert == "*" else insert.split()) and
                rule["update"] == update.split(), "unexpected original ACL column")
        pieces = ["SELECT"]
        for label in ("insert", "update"):
            cols = rule[label]
            if label == "insert" and cols == "*":
                pieces.append("INSERT")
            else:
                require(type(cols) in (list, tuple), "fixed ACL column list")
                _text_array(cols)
                if cols:
                    pieces.append(f"{label.upper()} (" + ", ".join(cols) + ")")
        result.append("GRANT " + ", ".join(pieces) + f" ON public.{relation} TO {RUNTIME};")
    return tuple(result)


def _catalog_acl_assertion(acl):
    rows = []
    for table, rule in acl.items():
        insert = rule["insert"]
        rows.append(f"('{table}', {'true' if insert == '*' else 'false'}, "
                    f"{_text_array([] if insert == '*' else insert)}, {_text_array(rule['update'])})")
    names = _text_array(_TABLES)
    runtime = f"(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{RUNTIME}')"
    installer = f"(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{INSTALLER}')"
    seq_names = _text_array(_SEQUENCE_TABLES)
    return _assert(f"""
    WITH expected(rel, whole_insert, insert_cols, update_cols) AS (VALUES {','.join(rows)}),
    tables AS (
      SELECT c.*, e.whole_insert, e.insert_cols, e.update_cols
      FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
      JOIN expected e ON e.rel=c.relname WHERE n.nspname='public'
    ), cols AS (
      SELECT t.oid, t.whole_insert, t.insert_cols,t.update_cols,a.attnum,a.attname,a.attacl
      FROM tables t JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid AND a.attnum>0 AND NOT a.attisdropped
    ), sequences AS (
      SELECT c.*, t FROM pg_catalog.pg_class c
      JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace AND n.nspname='public'
      LEFT JOIN pg_catalog.unnest({_text_array((*_SEQUENCE_TABLES, _SEQUENCE_PASSIVE))}) t
        ON c.oid=pg_catalog.pg_get_serial_sequence('public.'||t,'id')::pg_catalog.regclass
      WHERE c.relkind='S'
    )
    SELECT
      (SELECT count(*)={len(_TABLES)} FROM tables)
      AND NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname='public' AND c.relkind NOT IN ('i','S')
          AND (c.relkind<>'r' OR NOT c.relname=ANY({names})))
      AND NOT EXISTS (SELECT 1 FROM tables t WHERE
          t.relkind<>'r' OR t.relpersistence<>'p' OR t.relowner<>{installer} OR t.reltablespace<>0
          OR t.relrowsecurity OR t.relforcerowsecurity OR t.relhasrules
          OR EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE t.oid IN(i.inhparent,i.inhrelid))
          OR EXISTS (SELECT 1 FROM pg_catalog.pg_trigger g WHERE g.tgrelid=t.oid AND NOT g.tgisinternal)
          OR EXISTS (SELECT 1 FROM pg_catalog.pg_index i WHERE i.indrelid=t.oid
              AND NOT (i.indisvalid AND i.indisready AND i.indislive))
          OR EXISTS (SELECT 1 FROM pg_catalog.pg_constraint k WHERE k.conrelid=t.oid
              AND NOT (k.convalidated AND k.conenforced))
          OR NOT pg_catalog.has_table_privilege({runtime},t.oid,'SELECT')
          OR pg_catalog.has_table_privilege({runtime},t.oid,'INSERT') IS DISTINCT FROM t.whole_insert
          OR pg_catalog.has_table_privilege({runtime},t.oid,'UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
          OR EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(t.relacl,pg_catalog.acldefault('r',t.relowner))) a
              WHERE a.grantee<>t.relowner AND (a.grantee<>{runtime} OR a.is_grantable
                  OR (a.privilege_type<>'SELECT' AND NOT (a.privilege_type='INSERT' AND t.whole_insert)))))
      AND NOT EXISTS (SELECT 1 FROM cols c WHERE
          pg_catalog.has_column_privilege({runtime},c.oid,c.attnum,'INSERT')
              IS DISTINCT FROM (c.whole_insert OR c.attname=ANY(c.insert_cols))
          OR pg_catalog.has_column_privilege({runtime},c.oid,c.attnum,'UPDATE')
              IS DISTINCT FROM (c.attname=ANY(c.update_cols))
          OR pg_catalog.has_column_privilege({runtime},c.oid,c.attnum,'REFERENCES')
          OR EXISTS (SELECT 1 FROM pg_catalog.aclexplode(c.attacl) a
              WHERE a.grantee<>{runtime} OR a.is_grantable OR NOT (
                    (a.privilege_type='INSERT' AND c.attname=ANY(c.insert_cols))
                    OR (a.privilege_type='UPDATE' AND c.attname=ANY(c.update_cols)))))
      AND (SELECT count(*)=6 FROM sequences)
      AND NOT EXISTS (SELECT 1 FROM sequences q WHERE
          q.t IS NULL OR q.relowner<>{installer} OR q.relpersistence<>'p' OR q.reltablespace<>0
          OR pg_catalog.has_sequence_privilege({runtime},q.oid,'USAGE') IS DISTINCT FROM (q.t=ANY({seq_names}))
          OR pg_catalog.has_sequence_privilege({runtime},q.oid,'SELECT,UPDATE')
          OR EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(q.relacl,pg_catalog.acldefault('S',q.relowner))) a
               WHERE a.grantee<>q.relowner AND (a.grantee<>{runtime} OR a.is_grantable
                     OR a.privilege_type<>'USAGE' OR NOT q.t=ANY({seq_names}))))
      AND EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a WHERE a.attrelid='public.options'::pg_catalog.regclass
          AND a.attname='qa_row_lock' AND a.atttypid='pg_catalog.bool'::pg_catalog.regtype
          AND NOT (a.attnotnull OR a.atthasdef OR a.attisdropped) AND a.attgenerated='' AND a.attidentity='')
      AND (SELECT count(*)=3 FROM cols WHERE oid='public.options'::pg_catalog.regclass)
      AND EXISTS (SELECT 1 FROM pg_catalog.pg_constraint k WHERE k.conrelid='public.options'::pg_catalog.regclass
          AND k.conname='scoped_chat_qa_row_lock_null' AND k.contype='c' AND k.convalidated AND k.conenforced
          AND pg_catalog.pg_get_expr(k.conbin,k.conrelid) IN ('(qa_row_lock IS NULL)','qa_row_lock IS NULL'))
      AND pg_catalog.has_database_privilege({runtime},'{DATABASE}','CONNECT')
      AND NOT pg_catalog.has_database_privilege({runtime},'{DATABASE}','CREATE,TEMPORARY,CONNECT WITH GRANT OPTION')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_database d
        CROSS JOIN LATERAL pg_catalog.aclexplode(COALESCE(d.datacl,pg_catalog.acldefault('d',d.datdba))) a
        WHERE d.datname='{DATABASE}' AND a.grantee<>d.datdba
          AND (a.grantee<>{runtime} OR a.is_grantable OR a.privilege_type<>'CONNECT'))
      AND pg_catalog.has_schema_privilege({runtime},'public','USAGE')
      AND NOT pg_catalog.has_schema_privilege({runtime},'public','CREATE,USAGE WITH GRANT OPTION')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace n
        CROSS JOIN LATERAL pg_catalog.aclexplode(COALESCE(n.nspacl,pg_catalog.acldefault('n',n.nspowner))) a
        WHERE n.nspname='public' AND a.grantee<>n.nspowner
          AND (a.grantee<>{runtime} OR a.is_grantable OR a.privilege_type<>'USAGE'))
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_default_acl)
    """, "runtime_acl_catalog_refused")


def _guard_catalog_assertion():
    runtime = f"(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{RUNTIME}')"
    control = f"(SELECT oid FROM pg_catalog.pg_roles WHERE rolname='{CONTROL}')"
    return _assert(f"""
    SELECT
      n.nspowner={control} AND p.proowner={control} AND c.relowner={control}
      AND p.prosecdef AND p.prokind='f' AND p.proretset AND p.provolatile='v' AND p.proparallel='u'
      AND p.prosupport::pg_catalog.oid=0 AND l.lanname='plpgsql'
      AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']::pg_catalog.text[]
      AND pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')='{GUARD_SHA256}'
      AND pg_catalog.has_schema_privilege({runtime}, n.oid,'USAGE')
      AND NOT pg_catalog.has_schema_privilege({runtime}, n.oid,'CREATE,USAGE WITH GRANT OPTION')
      AND pg_catalog.has_function_privilege({runtime}, p.oid,'EXECUTE')
      AND NOT pg_catalog.has_function_privilege({runtime}, p.oid,'EXECUTE WITH GRANT OPTION')
      AND pg_catalog.has_function_privilege({control}, 'pg_catalog.pg_control_system()', 'EXECUTE')
      AND NOT pg_catalog.has_function_privilege({runtime}, 'pg_catalog.pg_control_system()', 'EXECUTE')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(n.nspacl) a
          WHERE a.grantee<>n.nspowner AND (a.grantee<>{runtime} OR a.is_grantable OR a.privilege_type<>'USAGE'))
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
          WHERE a.grantee<>p.proowner AND (a.grantee<>{runtime} OR a.is_grantable OR a.privilege_type<>'EXECUTE'))
      AND c.relkind='r' AND c.relpersistence='p' AND c.reltablespace=0
      AND NOT (c.relrowsecurity OR c.relforcerowsecurity OR c.relhasrules)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE c.oid IN(i.inhrelid,i.inhparent))
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
      AND NOT pg_catalog.has_table_privilege({runtime}, c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
      AND NOT pg_catalog.has_any_column_privilege({runtime},c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(c.relacl) a WHERE a.grantee<>c.relowner)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute col CROSS JOIN LATERAL pg_catalog.aclexplode(col.attacl) a
                      WHERE col.attrelid=c.oid AND a.grantee<>c.relowner)
    FROM pg_catalog.pg_namespace n
    JOIN pg_catalog.pg_class c ON c.relnamespace=n.oid AND c.relname='guard'
    JOIN pg_catalog.pg_proc p ON p.pronamespace=n.oid
        AND p.oid=pg_catalog.to_regprocedure('{SCHEMA}.require_writer(pg_catalog.int8,pg_catalog.text)')
    JOIN pg_catalog.pg_language l ON l.oid=p.prolang
    WHERE n.nspname='{SCHEMA}'
    """, "scoped_guard_catalog_refused")


def _empty_assertion():
    emptiness = " AND ".join("NOT EXISTS (SELECT 1 FROM public." + name + ")"
                             for name in _TABLES if name != "scoped_chat_original_qa_manifest")
    return _assert(f"""
      {emptiness}
      AND (SELECT count(*)=1 AND bool_and(fixture='newapi_scoped_original_owner_v1'
           AND scope='empty_fixture') FROM public.scoped_chat_original_qa_manifest)
      AND (SELECT count(*)=1 AND bool_and(singleton AND generation=1
           AND login_oid=pg_catalog.current_setting('qa.runtime_oid')::pg_catalog.oid)
           FROM {SCHEMA}.guard)
    """, "scoped_fixture_not_empty")


def read_runtime_oid(system_id):
    """Run only in the distinct, requalified dedicated-DB bootstrap phase."""
    return (Statement("BEGIN READ ONLY"), *_SESSION, _system_identity(system_id), _preflight(DATABASE),
            Statement(f"SELECT oid::pg_catalog.text FROM pg_catalog.pg_roles WHERE rolname='{RUNTIME}'"),
            Statement("ROLLBACK"))


def _sealed_roles_condition():
    return f"""
    (SELECT count(*)=4 AND bool_and(
        rolcanlogin = (rolname='{RUNTIME}') AND NOT (rolsuper OR rolcreatedb
         OR rolcreaterole OR rolreplication OR rolbypassrls)
        AND (rolname='{BOOTSTRAP}' OR NOT rolinherit))
     FROM pg_catalog.pg_roles
     WHERE rolname IN ('{BOOTSTRAP}', '{INSTALLER}', '{CONTROL}', '{RUNTIME}'))
    AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles r
      ON r.oid=m.member OR r.oid=m.roleid
      WHERE r.rolname IN ('{BOOTSTRAP}', '{INSTALLER}', '{CONTROL}', '{RUNTIME}'))
    """


def seal_transaction(system_id, login_oid, acl):
    """Seal on one qualified bootstrap connection, then reap that psql process."""
    require(valid_oid(login_oid) and set(acl) == set(_TABLES), "invalid final seal fixture inputs")
    _acl_grants(acl)  # verify fixed column sets again before any SQL plan
    disable_installer = Statement(f"ALTER ROLE {INSTALLER} NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD NULL")
    secrets_before = _assert(f"""
      (SELECT count(*)=4 AND count(*) FILTER(WHERE rolpassword IS NOT NULL)=2
         AND bool_and((rolpassword IS NOT NULL)=(rolname IN ('{BOOTSTRAP}','{RUNTIME}')))
       FROM pg_catalog.pg_authid WHERE rolname IN ('{BOOTSTRAP}','{INSTALLER}','{CONTROL}','{RUNTIME}'))
    """, "unexpected_bootstrap_password_state")
    return (Statement("BEGIN"), *_SESSION, _system_identity(system_id), _preflight(DATABASE),
            _binding("runtime_oid", str(login_oid)), _catalog_acl_assertion(acl), _guard_catalog_assertion(),
            _empty_assertion(), disable_installer, secrets_before, BOOTSTRAP_SEAL,
            _assert(_sealed_roles_condition(), "sealed_roles_refused"), Statement("COMMIT"))


def runtime_readback(system_id, login_oid, nonce):
    """One closure-proof query path after the bootstrap child has exited.

    The SECURITY DEFINER guard internally takes FOR SHARE; explicit READ ONLY
    would fail the original guard. Only SELECTs, assertions and ROLLBACK occur
    in this READ WRITE transaction, with no write/grant/role command.
    """
    require(valid_oid(login_oid) and hex_secret(nonce), "invalid runtime readback input")
    _system_identity(system_id)  # validation only; bootstrap GUC does not travel here
    boundary = _assert(f"""
      pg_catalog.current_database()='{DATABASE}' AND session_user='{RUNTIME}' AND current_user='{RUNTIME}'
      AND pg_catalog.inet_server_addr()='127.0.0.1'::pg_catalog.inet AND pg_catalog.inet_server_port()={PORT}
      AND pg_catalog.current_setting('server_version_num')='180006'
      AND pg_catalog.current_setting('fsync')='on' AND pg_catalog.current_setting('full_page_writes')='on'
      AND pg_catalog.current_setting('synchronous_commit')='on'
      AND pg_catalog.current_setting('max_prepared_transactions')='0' AND NOT pg_catalog.pg_is_in_recovery()
      AND (SELECT count(*)=1 FROM pg_catalog.pg_stat_activity WHERE backend_type='client backend')
      AND ({_sealed_roles_condition()})
    """, "runtime_handoff_identity_refused")
    # Return no password, nonce, DSN, guard text, SQL diagnostics or synthetic data.
    live_echo = Statement(f"""
      SELECT pg_catalog.json_build_object(
        'system_id', g.system_identifier, 'database_oid',g.database_oid::pg_catalog.int8,
        'login_oid',g.login_oid::pg_catalog.int8,'generation',g.generation,
        'control_owner_oid', (SELECT oid::pg_catalog.int8 FROM pg_catalog.pg_roles WHERE rolname='{CONTROL}'),
        'guard_sha256','{GUARD_SHA256}', 'server_version_num',180006,
        'bootstrap_disconnected',true,'installer_sealed',true,
        'control_nologin',true,'durability_on',true,'port',{PORT})
      FROM {SCHEMA}.require_writer(1, $1::pg_catalog.text) g
      WHERE g.system_identifier=$2::pg_catalog.text AND g.login_oid=$3::pg_catalog.oid
        AND g.generation=1 AND g.database_oid=(SELECT oid FROM pg_catalog.pg_database WHERE datname='{DATABASE}')
    """.strip(), (nonce, system_id, str(login_oid)))
    return (Statement("BEGIN READ WRITE"), *_SESSION, boundary, _guard_catalog_assertion(), live_echo, Statement("ROLLBACK"))


def verify_runtime_receipt(value, system_id, login_oid):
    _system_identity(system_id)
    require(valid_oid(login_oid), "invalid runtime OID")
    fixed = {"system_id": system_id, "login_oid": login_oid, "generation": 1,
             "guard_sha256": GUARD_SHA256, "server_version_num": 180006,
             "bootstrap_disconnected": True, "installer_sealed": True,
             "control_nologin": True, "durability_on": True, "port": PORT}
    require(type(value) is dict and set(value) == set(fixed) | {"database_oid", "control_owner_oid"}
            and all(type(value[k]) is type(v) and value[k] == v for k, v in fixed.items())
            and valid_oid(value["database_oid"]) and valid_oid(value["control_owner_oid"])
            and value["control_owner_oid"] != login_oid, "invalid sealed runtime receipt")
    return dict(value)


def parse_runtime_receipt(raw, system_id, login_oid):
    """Accept exactly one bounded psql tuple-only sanitized JSON row."""
    require(type(raw) is bytes and 0 < len(raw) <= 4096 and raw.count(b"\n") == 1
            and raw.endswith(b"\n"), "invalid runtime receipt framing")
    def unique(pairs):
        result = {}
        for key, value in pairs:
            require(key not in result, "duplicate runtime receipt key")
            result[key] = value
        return result
    try:
        value = json.loads(raw.decode("ascii"), object_pairs_hook=unique)
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise Refused("invalid runtime receipt serialization") from None
    return verify_runtime_receipt(value, system_id, login_oid)


def parse_runtime_oid(raw):
    require(type(raw) is bytes and re.fullmatch(rb"[1-9][0-9]{0,9}\n", raw) is not None,
            "invalid owned runtime OID framing")
    value = int(raw)
    require(valid_oid(value), "invalid owned runtime OID range")
    return value


def _bounded_psql(plan):
    """Rendering only; private fixed plans, never an SQL execution API.

    PG18's \\bind switches exactly the next query to extended protocol. The
    query buffer must contain no trailing semicolon before \\bind. Parameters
    are restricted to generated hex or canonical decimal by the plan builders.
    The resulting script contains secrets: send over one private pipe then
    discard; no file, logs, repr, exception or persisted scripts.
    """
    require(type(plan) is tuple and 0 < len(plan) <= 1024, "invalid fixed psql plan extent")
    lines = []
    for step in plan:
        require(type(step) is Statement and type(step.sql) is str and 0 < len(step.sql) <= 65536
                and "\x00" not in step.sql and "\r" not in step.sql
                and not any(line.lstrip().startswith("\\") for line in step.sql.splitlines()),
                "unexpected SQL shape")
        sql = step.sql.strip().removesuffix(";")
        if not step.params:
            lines.append(sql + ";")
            continue
        require(all(type(x) is str and re.fullmatch(r"[0-9a-f]{1,16384}", x) is not None
                    for x in step.params) and len(step.params) <= 3, "unexpected binding shape")
        lines.extend((sql, "\\bind " + " ".join(step.params)))
        if sql.startswith("SELECT pg_catalog.set_config('qa."):
            lines.extend(("\\gset qa_", "\\unset qa_bound"))
        else:
            lines.append("\\g")
    result = ("\n".join(lines) + "\n").encode("utf-8")
    require(len(result) <= 2 << 20, "sealed psql script too large")
    return result


_PHASES = {
    "roles": ("postgres", BOOTSTRAP, 20, 0),
    "read_runtime_oid": (DATABASE, BOOTSTRAP, 10, 11),
    "schema": (DATABASE, BOOTSTRAP, 45, 0),
    "seal": (DATABASE, BOOTSTRAP, 12, 0),
    "runtime_readback": (DATABASE, RUNTIME, 10, 4096),
}
_PSQL = "/fixture/runtime/pg18.6/bin/psql"
_LIB = "/fixture/runtime/pg18.6/lib"
_ROOT = "/tmp/scoped-chat-pg-owned"


@dataclass(frozen=True)
class PsqlInvocation:
    args: tuple[str, ...]
    env: dict[str, str]
    cwd: str
    timeout_seconds: int
    stdout_limit: int
    pass_fds: tuple[int, ...]


def psql_invocation(phase, owned_passfile_fd):
    """Render the fixed transport contract; no execution or target adoption.

    The owner opens a fresh mode-0600 regular passfile in its private directory,
    writes the one exact generated entry, rewinds and unlinks that *own* file,
    then gives the pinned child precisely this FD via pass_fds. The connection
    never inherits service files, PG*, SQL_DSN, credentials or shell commands.
    """
    require(type(phase) is str and phase in _PHASES, "unknown fixed psql phase")
    require(type(owned_passfile_fd) is int and 3 <= owned_passfile_fd <= 1023,
            "invalid private psql passfile descriptor")
    database, role, timeout, extent = _PHASES[phase]
    return PsqlInvocation(
        (_PSQL, "-X", "--no-password", "--quiet", "--no-align", "--tuples-only",
         "--set=ON_ERROR_STOP=1", "--set=VERBOSITY=terse", "--set=SHOW_CONTEXT=never",
         "--set=ECHO=none", "--set=ECHO_HIDDEN=off", "--file=-", "--host=127.0.0.1",
         f"--port={PORT}", f"--dbname={database}", f"--username={role}"),
        {"PATH": "/usr/bin:/bin", "HOME": _ROOT, "LANG": "C", "LC_ALL": "C", "TZ": "UTC",
         "LD_LIBRARY_PATH": _LIB, "PGHOSTADDR": "127.0.0.1", "PGSSLMODE": "disable",
         "PGGSSENCMODE": "disable", "PGCONNECT_TIMEOUT": "3",
         "PGPASSFILE": f"/proc/self/fd/{owned_passfile_fd}", "PGAPPNAME": f"newapi_scoped_seal_{phase}"},
        _ROOT, timeout, extent, (owned_passfile_fd,),
    )


def passfile_source(phase, generated_password):
    """Private, single-entry credentials. Never send as evidence or argv."""
    require(type(phase) is str and phase in _PHASES and hex_secret(generated_password),
            "invalid fresh passfile request")
    db, role, _, _ = _PHASES[phase]
    return f"127.0.0.1:{PORT}:{db}:{role}:{generated_password}\n".encode("ascii")
