-- Install only after setup.sql in the same guarded synthetic fixture transaction.
-- The bootstrap administrator alone calls this function; ordinary logins have
-- neither private-schema access nor EXECUTE. A timeout is never a rollback proof.
CREATE FUNCTION iwf_private.advance_gate(p_request text, p_previous bigint, p_next bigint, p_login oid) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE g iwf_private.gate%ROWTYPE; r iwf_private.receipts%ROWTYPE; bound_generation bigint;
BEGIN
  -- Validate before looking up a receipt. SQL NULL must never turn a mismatch
  -- condition into UNKNOWN and accidentally accept a changed replay.
  IF p_request IS NULL OR p_request !~ '^[a-z][a-z0-9-]{0,79}$'
     OR p_previous IS NULL OR p_previous < 1 OR p_previous >= 9223372036854775807
     OR p_next IS NULL OR p_next < 1 OR p_login IS NULL OR p_login = 0 THEN
    RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='isolated_cutover_invalid_shape';
  END IF;
  SELECT * INTO STRICT g FROM iwf_private.gate WHERE singleton FOR UPDATE;
  SELECT * INTO r FROM iwf_private.receipts WHERE request_id = p_request;
  IF FOUND THEN
    IF r.previous_generation IS DISTINCT FROM p_previous OR r.next_generation IS DISTINCT FROM p_next OR r.next_login_oid IS DISTINCT FROM p_login
       OR g.generation IS DISTINCT FROM r.next_generation OR g.login_oid IS DISTINCT FROM r.next_login_oid THEN
      RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='isolated_cutover_replay_mismatch';
    END IF;
    RETURN r.next_generation;
  END IF;
  SELECT generation INTO bound_generation FROM iwf_private.identities WHERE login_oid = p_login;
  IF bound_generation IS DISTINCT FROM p_next OR g.generation IS DISTINCT FROM p_previous
     OR p_next IS DISTINCT FROM p_previous + 1 THEN
    RAISE EXCEPTION USING ERRCODE='22023', MESSAGE='isolated_cutover_compare_failed';
  END IF;
  UPDATE iwf_private.gate SET generation=p_next, login_oid=p_login WHERE singleton;
  INSERT INTO iwf_private.receipts VALUES(p_request,p_previous,p_next,p_login);
  RETURN p_next;
END $$;
ALTER FUNCTION iwf_private.advance_gate(text,bigint,bigint,oid) OWNER TO iwf_owner;
REVOKE ALL ON FUNCTION iwf_private.advance_gate(text,bigint,bigint,oid) FROM PUBLIC;
