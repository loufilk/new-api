-- SOURCE-ONLY FIXTURE. Never apply this to an application database.
-- The tagged harness must verify its dedicated cluster in this same transaction
-- before substituting the two in-memory, random password literals below.
CREATE ROLE iwf_owner NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE iwf_dml NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE iwf_old LOGIN INHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD __OLD_PASSWORD__;
CREATE ROLE iwf_new LOGIN INHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD __NEW_PASSWORD__;
GRANT iwf_dml TO iwf_old, iwf_new WITH INHERIT TRUE, SET TRUE;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA iwf_private AUTHORIZATION iwf_owner;
CREATE SCHEMA iwf_data AUTHORIZATION iwf_owner;
REVOKE ALL ON SCHEMA iwf_private, iwf_data FROM PUBLIC;
CREATE TABLE iwf_private.identities (login_oid oid PRIMARY KEY, generation bigint UNIQUE NOT NULL CHECK (generation > 0));
INSERT INTO iwf_private.identities VALUES ('iwf_old'::regrole::oid, 1), ('iwf_new'::regrole::oid, 2);
CREATE TABLE iwf_private.gate (singleton boolean PRIMARY KEY CHECK (singleton), generation bigint NOT NULL, login_oid oid NOT NULL REFERENCES iwf_private.identities);
INSERT INTO iwf_private.gate VALUES (true, 1, 'iwf_old'::regrole::oid);
CREATE TABLE iwf_private.receipts (request_id text PRIMARY KEY, previous_generation bigint NOT NULL, next_generation bigint UNIQUE NOT NULL, next_login_oid oid NOT NULL);
CREATE TABLE iwf_data.wallet_entries (id bigint PRIMARY KEY, amount bigint NOT NULL);
CREATE TABLE iwf_data.usage_entries (id bigint PRIMARY KEY, amount bigint NOT NULL);
ALTER TABLE iwf_private.identities OWNER TO iwf_owner;
ALTER TABLE iwf_private.gate OWNER TO iwf_owner;
ALTER TABLE iwf_private.receipts OWNER TO iwf_owner;
ALTER TABLE iwf_data.wallet_entries OWNER TO iwf_owner;
ALTER TABLE iwf_data.usage_entries OWNER TO iwf_owner;

CREATE FUNCTION iwf_private.require_writer() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE login_identity oid; gate_generation bigint; gate_login oid; bound_generation bigint;
BEGIN
  SELECT oid INTO login_identity FROM pg_catalog.pg_roles WHERE rolname = session_user;
  -- FOR SHARE is retained to transaction end. A stale REPEATABLE READ snapshot
  -- must serialize-fail rather than use an obsolete gate version after cutover.
  SELECT generation, login_oid INTO STRICT gate_generation, gate_login
    FROM iwf_private.gate WHERE singleton FOR SHARE;
  SELECT generation INTO bound_generation FROM iwf_private.identities WHERE login_oid = login_identity;
  IF bound_generation IS NULL OR gate_login <> login_identity OR gate_generation <> bound_generation THEN
    RAISE EXCEPTION USING ERRCODE = '42501', MESSAGE = 'isolated_writer_generation_denied';
  END IF;
  RETURN NULL;
END $$;
ALTER FUNCTION iwf_private.require_writer() OWNER TO iwf_owner;
REVOKE ALL ON FUNCTION iwf_private.require_writer() FROM PUBLIC;
CREATE TRIGGER iwf_guard BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON iwf_data.wallet_entries FOR EACH STATEMENT EXECUTE FUNCTION iwf_private.require_writer();
CREATE TRIGGER iwf_guard BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON iwf_data.usage_entries FOR EACH STATEMENT EXECUTE FUNCTION iwf_private.require_writer();
ALTER TABLE iwf_data.wallet_entries ENABLE ALWAYS TRIGGER iwf_guard;
ALTER TABLE iwf_data.usage_entries ENABLE ALWAYS TRIGGER iwf_guard;
GRANT USAGE ON SCHEMA iwf_data TO iwf_dml;
GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON iwf_data.wallet_entries, iwf_data.usage_entries TO iwf_dml;

-- Deliberately grant a narrow definer bridge to exercise session_user binding;
-- its owner cannot turn an obsolete LOGIN into a current writer.
CREATE FUNCTION iwf_data.definer_insert(bigint) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog
AS 'INSERT INTO iwf_data.usage_entries(id,amount) VALUES ($1,1)';
ALTER FUNCTION iwf_data.definer_insert(bigint) OWNER TO iwf_owner;
REVOKE ALL ON FUNCTION iwf_data.definer_insert(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION iwf_data.definer_insert(bigint) TO iwf_dml;
