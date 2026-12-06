-- SOURCE ONLY. Never apply to a NewAPI database or run unguarded.
-- The new double-tagged harness must run its disposable PG18.6 preflight in
-- THIS transaction before substituting two in-memory synthetic passwords.
CREATE ROLE iwf_chat_owner NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE iwf_chat_new LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD __CHAT_NEW_PASSWORD__;
CREATE ROLE iwf_chat_old LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD __CHAT_OLD_PASSWORD__;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA iwf_chat_private AUTHORIZATION iwf_chat_owner;
CREATE SCHEMA iwf_chat_api AUTHORIZATION iwf_chat_owner;
REVOKE ALL ON SCHEMA iwf_chat_private, iwf_chat_api FROM PUBLIC;

CREATE TABLE iwf_chat_private.principals (
  purpose text PRIMARY KEY CHECK (purpose IN ('scoped','old')),
  login_oid oid UNIQUE NOT NULL
);
INSERT INTO iwf_chat_private.principals VALUES
  ('scoped','iwf_chat_new'::regrole::oid), ('old','iwf_chat_old'::regrole::oid);

CREATE TABLE iwf_chat_private.keys (
  key_id bigint PRIMARY KEY CHECK (key_id > 0),
  user_id bigint NOT NULL CHECK (user_id > 0),
  revision bigint NOT NULL CHECK (revision > 0),
  enabled boolean NOT NULL,
  finite boolean NOT NULL,
  expires_at timestamptz NOT NULL
);
INSERT INTO iwf_chat_private.keys VALUES (17, 11, 4, true, true, 'infinity'::timestamptz);

CREATE TABLE iwf_chat_private.owners (
  request_id text PRIMARY KEY CHECK (request_id ~ '^synthetic-[a-z0-9][a-z0-9-]{0,37}$'),
  user_id bigint NOT NULL CHECK (user_id = 11),
  key_id bigint NOT NULL REFERENCES iwf_chat_private.keys CHECK (key_id = 17),
  key_revision bigint NOT NULL CHECK (key_revision > 0),
  amount bigint NOT NULL CHECK (amount = 100),
  held_from_wallet bigint NOT NULL CHECK (held_from_wallet = amount),
  held_from_key bigint NOT NULL CHECK (held_from_key = amount),
  state text NOT NULL CHECK (state IN ('held_v2','delivery_unknown_v2','refund_ready_v2','settlement_review_v2')),
  diagnostic text NOT NULL DEFAULT '' CHECK (diagnostic IN ('','scoped_dispatch_claimed')),
  prehold_nonce uuid UNIQUE,
  prehold_xid xid8,
  prehold_login oid,
  prehold_backend integer,
  CHECK (
    (prehold_nonce IS NULL AND prehold_xid IS NULL AND prehold_login IS NULL AND prehold_backend IS NULL) OR
    (prehold_nonce IS NOT NULL AND prehold_xid IS NOT NULL AND prehold_login IS NOT NULL AND prehold_backend IS NOT NULL AND prehold_backend > 0)
  ),
  CHECK ((state = 'delivery_unknown_v2') = (diagnostic = 'scoped_dispatch_claimed'))
);

-- An older ordinary held owner carries no new prehold witness.
INSERT INTO iwf_chat_private.owners
  (request_id,user_id,key_id,key_revision,amount,held_from_wallet,held_from_key,state)
VALUES ('synthetic-historical',11,17,4,100,100,100,'held_v2');

CREATE TABLE iwf_chat_private.claims (
  request_id text PRIMARY KEY REFERENCES iwf_chat_private.owners,
  claim_nonce uuid NOT NULL UNIQUE,
  invocation_nonce uuid NOT NULL UNIQUE,
  prehold_xid xid8 NOT NULL,
  login_oid oid NOT NULL,
  key_revision bigint NOT NULL CHECK (key_revision > 0),
  attempt smallint NOT NULL CHECK (attempt = 1),
  channel_id bigint NOT NULL CHECK (channel_id = 21),
  egress_epoch bigint NOT NULL CHECK (egress_epoch = 3),
  profile text NOT NULL CHECK (profile = 'synthetic-isolated-short'),
  model_name text NOT NULL CHECK (model_name = 'synthetic-model'),
  use_group text NOT NULL CHECK (use_group = 'synthetic-group'),
  amount bigint NOT NULL CHECK (amount = 100),
  cap bigint NOT NULL CHECK (cap = 32),
  ingress_digest bytea NOT NULL CHECK (octet_length(ingress_digest) = 32),
  wire_digest bytea NOT NULL CHECK (octet_length(wire_digest) = 32),
  tariff_digest bytea NOT NULL CHECK (octet_length(tariff_digest) = 32)
);

ALTER TABLE iwf_chat_private.principals OWNER TO iwf_chat_owner;
ALTER TABLE iwf_chat_private.keys OWNER TO iwf_chat_owner;
ALTER TABLE iwf_chat_private.owners OWNER TO iwf_chat_owner;
ALTER TABLE iwf_chat_private.claims OWNER TO iwf_chat_owner;

CREATE FUNCTION iwf_chat_private.require_login(p_purpose text) RETURNS oid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE who oid;
BEGIN
  SELECT r.oid INTO who FROM pg_catalog.pg_roles r WHERE r.rolname=session_user;
  IF who IS NULL OR NOT EXISTS (
    SELECT 1 FROM iwf_chat_private.principals p WHERE p.purpose=p_purpose AND p.login_oid=who
  ) THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='synthetic_chat_principal_denied';
  END IF;
  RETURN who;
END;
$$;

CREATE FUNCTION iwf_chat_api.fresh_held(p_request text, p_revision bigint)
RETURNS TABLE(prehold_nonce uuid, prehold_xid text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE who oid; k iwf_chat_private.keys%ROWTYPE;
        fresh_nonce uuid; origin_tx xid8; applied bigint;
BEGIN
  who:=iwf_chat_private.require_login('scoped');
  IF p_request IS NULL OR p_request !~ '^synthetic-[a-z0-9][a-z0-9-]{0,37}$' OR p_revision IS NULL OR p_revision <= 0 THEN
    RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='synthetic_chat_input_denied';
  END IF;
  -- Prehold seeds a synthetic owner only. It performs no real quota movement.
  -- First probe/lock the request, even though a new request has no owner row.
  PERFORM 1 FROM iwf_chat_private.owners o WHERE o.request_id=p_request FOR UPDATE;
  IF FOUND THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_hold_not_fresh';
  END IF;
  SELECT * INTO STRICT k FROM iwf_chat_private.keys a WHERE a.key_id=17 FOR UPDATE;
  IF k.user_id<>11 OR k.revision<>p_revision OR NOT k.enabled OR NOT k.finite OR k.expires_at<=clock_timestamp() THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_key_stale';
  END IF;
  fresh_nonce:=pg_catalog.gen_random_uuid();
  origin_tx:=pg_catalog.pg_current_xact_id();
  INSERT INTO iwf_chat_private.owners
    (request_id,user_id,key_id,key_revision,amount,held_from_wallet,held_from_key,state,
     prehold_nonce,prehold_xid,prehold_login,prehold_backend)
  VALUES (p_request,11,17,p_revision,100,100,100,'held_v2',fresh_nonce,origin_tx,who,pg_catalog.pg_backend_pid())
  ON CONFLICT (request_id) DO NOTHING;
  GET DIAGNOSTICS applied=ROW_COUNT;
  IF applied<>1 THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_hold_not_fresh';
  END IF;
  RETURN QUERY SELECT fresh_nonce, origin_tx::text;
END;
$$;

CREATE FUNCTION iwf_chat_api.mark_once(
  p_request text, p_nonce uuid, p_origin text, p_revision bigint,
  p_ingress bytea, p_wire bytea, p_tariff bytea,
  p_cap bigint, p_epoch bigint
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE who oid; o iwf_chat_private.owners%ROWTYPE; k iwf_chat_private.keys%ROWTYPE;
        claim uuid; applied bigint;
BEGIN
  who:=iwf_chat_private.require_login('scoped');
  IF p_request IS NULL OR p_request !~ '^synthetic-[a-z0-9][a-z0-9-]{0,37}$' OR p_nonce IS NULL
    OR p_origin IS NULL OR p_origin !~ '^[0-9]{1,20}$' OR p_revision IS NULL OR p_revision <= 0
    OR p_ingress IS DISTINCT FROM pg_catalog.decode(pg_catalog.repeat('01',32),'hex')
    OR p_wire IS DISTINCT FROM pg_catalog.decode(pg_catalog.repeat('02',32),'hex')
    OR p_tariff IS DISTINCT FROM pg_catalog.decode(pg_catalog.repeat('03',32),'hex')
    OR p_cap IS DISTINCT FROM 32::bigint OR p_epoch IS DISTINCT FROM 3::bigint THEN
    RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='synthetic_chat_input_denied';
  END IF;
  SELECT * INTO o FROM iwf_chat_private.owners a WHERE a.request_id=p_request FOR UPDATE;
  IF NOT FOUND OR o.state<>'held_v2' OR o.diagnostic<>''
    OR o.prehold_nonce IS DISTINCT FROM p_nonce OR o.prehold_xid::text IS DISTINCT FROM p_origin
    OR o.prehold_login IS DISTINCT FROM who OR o.prehold_backend IS DISTINCT FROM pg_catalog.pg_backend_pid()
    OR o.prehold_xid IS NOT DISTINCT FROM pg_catalog.pg_current_xact_id_if_assigned()
    OR o.key_revision<>p_revision OR o.amount<>100 OR o.held_from_wallet<>o.amount OR o.held_from_key<>o.amount THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_hold_not_eligible';
  END IF;
  SELECT * INTO k FROM iwf_chat_private.keys a WHERE a.key_id=o.key_id FOR UPDATE;
  IF NOT FOUND OR k.user_id<>o.user_id OR k.revision<>p_revision OR NOT k.enabled OR NOT k.finite OR k.expires_at<=clock_timestamp() THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_key_stale';
  END IF;
  IF EXISTS (SELECT 1 FROM iwf_chat_private.claims a WHERE a.request_id=p_request) THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_claim_exists';
  END IF;
  claim:=pg_catalog.gen_random_uuid();
  INSERT INTO iwf_chat_private.claims
    (request_id,claim_nonce,invocation_nonce,prehold_xid,login_oid,key_revision,attempt,
     channel_id,egress_epoch,profile,model_name,use_group,amount,cap,ingress_digest,wire_digest,tariff_digest)
  VALUES (p_request,claim,p_nonce,o.prehold_xid,who,p_revision,1,21,p_epoch,'synthetic-isolated-short',
    'synthetic-model','synthetic-group',o.amount,p_cap,p_ingress,p_wire,p_tariff);
  UPDATE iwf_chat_private.owners a SET state='delivery_unknown_v2', diagnostic='scoped_dispatch_claimed'
   WHERE a.request_id=p_request AND a.state='held_v2' AND a.diagnostic='';
  GET DIAGNOSTICS applied=ROW_COUNT;
  IF applied<>1 THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_mark_failed';
  END IF;
  -- NOT authority. Until outer COMMIT this is only a proposed SQL row nonce.
  RETURN claim;
END;
$$;

-- State predicate analogues, not old NewAPI binaries, workers, or money code.
CREATE FUNCTION iwf_chat_api.old_admit(p_request text, p_kind text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE applied bigint;
BEGIN
  PERFORM iwf_chat_private.require_login('old');
  IF p_kind IS NULL OR p_kind NOT IN ('refund','settlement') THEN
    RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='synthetic_chat_input_denied';
  END IF;
  UPDATE iwf_chat_private.owners a
     SET state=CASE WHEN p_kind='refund' THEN 'refund_ready_v2' ELSE 'settlement_review_v2' END
   WHERE a.request_id=p_request AND a.state='held_v2' AND a.diagnostic='';
  GET DIAGNOSTICS applied=ROW_COUNT;
  IF applied<>1 THEN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='synthetic_chat_old_owner_denied';
  END IF;
END;
$$;

ALTER FUNCTION iwf_chat_private.require_login(text) OWNER TO iwf_chat_owner;
ALTER FUNCTION iwf_chat_api.fresh_held(text,bigint) OWNER TO iwf_chat_owner;
ALTER FUNCTION iwf_chat_api.mark_once(text,uuid,text,bigint,bytea,bytea,bytea,bigint,bigint) OWNER TO iwf_chat_owner;
ALTER FUNCTION iwf_chat_api.old_admit(text,text) OWNER TO iwf_chat_owner;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA iwf_chat_private, iwf_chat_api FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA iwf_chat_private FROM PUBLIC, iwf_chat_old, iwf_chat_new;
GRANT USAGE ON SCHEMA iwf_chat_api TO iwf_chat_old, iwf_chat_new;
GRANT EXECUTE ON FUNCTION iwf_chat_api.fresh_held(text,bigint) TO iwf_chat_new;
GRANT EXECUTE ON FUNCTION iwf_chat_api.mark_once(text,uuid,text,bigint,bytea,bytea,bytea,bigint,bigint) TO iwf_chat_new;
GRANT EXECUTE ON FUNCTION iwf_chat_api.old_admit(text,text) TO iwf_chat_old;
