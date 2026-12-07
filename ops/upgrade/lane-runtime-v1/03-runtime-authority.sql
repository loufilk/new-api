-- Included by the fresh-only installer; every object commits with the financial
-- invariants and restricted roles. No environment GUC can authorize root money.
CREATE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path TO pg_catalog SET row_security TO off AS $runtime_body$
DECLARE i newapi_funded_lane_control_v1.installation%ROWTYPE; actual_login oid; actual_db oid;
BEGIN
 SELECT oid INTO STRICT actual_login FROM pg_catalog.pg_roles WHERE rolname=session_user;
 SELECT oid INTO STRICT actual_db FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database();
 SELECT * INTO STRICT i FROM newapi_funded_lane_control_v1.installation WHERE singleton FOR SHARE;
 IF i.version IS DISTINCT FROM 'funded-lane-v1' OR i.phase IS DISTINCT FROM 'active'
    OR i.generation IS DISTINCT FROM p_generation OR i.candidate_sha256 IS DISTINCT FROM p_candidate
    OR i.login_oid IS DISTINCT FROM actual_login OR i.database_oid IS DISTINCT FROM actual_db
    OR i.system_identifier IS DISTINCT FROM (SELECT system_identifier::text FROM pg_catalog.pg_control_system())
    OR pg_catalog.current_setting('transaction_isolation')<>'read committed'
    OR pg_catalog.current_setting('transaction_read_only')<>'off' OR pg_catalog.pg_is_in_recovery() THEN
  RAISE EXCEPTION 'funded lane runtime authority denied' USING ERRCODE='42501';
 END IF;
 RETURN true;
END
$runtime_body$;

CREATE FUNCTION newapi_funded_lane_control_v1.prepare_transfer(p_kind text,p_user bigint,p_lane text,p_epoch bigint,p_id text,p_pending integer,p_quota bigint)
RETURNS void LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE i newapi_funded_lane_control_v1.installation%ROWTYPE; old newapi_funded_lane_control_v1.transfer_intents%ROWTYPE;
BEGIN
 SELECT * INTO STRICT i FROM newapi_funded_lane_control_v1.installation WHERE singleton;
 PERFORM newapi_funded_lane_control_v1.require_runtime(i.generation,i.candidate_sha256);
 IF p_user<1 OR p_epoch<1 OR p_kind NOT IN('allocation','return') OR p_lane!~'^[A-Za-z0-9_-]{1,64}$'
 OR p_id!~'^[A-Za-z0-9_-]{1,64}$' OR NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=p_user)
 OR (p_kind='allocation' AND (p_pending NOT BETWEEN 1 AND 4096 OR p_quota NOT BETWEEN 1 AND 2147483647)) THEN
  RAISE EXCEPTION 'invalid funded lane transfer intent' USING ERRCODE='23514';
 END IF;
 INSERT INTO newapi_funded_lane_control_v1.transfer_intents VALUES(pg_current_xact_id(),p_kind,p_user,p_lane,p_epoch,p_id,p_pending,p_quota) ON CONFLICT DO NOTHING;
 SELECT * INTO STRICT old FROM newapi_funded_lane_control_v1.transfer_intents WHERE prepared_xid=pg_current_xact_id();
 IF ROW(old.kind,old.user_id,old.lane_id,old.funding_epoch,old.transfer_id,old.max_pending,old.max_reserved_quota)
 IS DISTINCT FROM ROW(p_kind,p_user,p_lane,p_epoch,p_id,p_pending,p_quota) THEN
  RAISE EXCEPTION 'one original funded transfer per transaction' USING ERRCODE='23514';
 END IF;
END $$;

ALTER TABLE public.billing_lane_grants_v1
 ADD COLUMN max_pending integer NOT NULL,
 ADD COLUMN max_reserved_quota bigint NOT NULL,
 ADD CONSTRAINT funded_lane_runtime_local_caps_v1 CHECK(max_pending BETWEEN 1 AND 4096 AND max_reserved_quota BETWEEN 1 AND paid_budget AND open_requests<=max_pending AND held<=max_reserved_quota);
CREATE INDEX funded_lane_runtime_user_grants_v1 ON public.billing_lane_grants_v1(user_id,lane_id,funding_epoch) WHERE phase<>'drained';
CREATE INDEX funded_lane_runtime_owner_inventory_v1 ON public.billing_finalizations(lane_id_v1,lane_epoch_v1,request_id) WHERE source='lane_paid_v1';
CREATE INDEX funded_lane_runtime_recovery_v1 ON public.billing_finalizations(request_id) WHERE source='lane_paid_v1' AND state IN('lane_held_v1','lane_dispatched_v1','lane_unknown_v1','lane_observed_v1','lane_review_v1');

CREATE FUNCTION newapi_funded_lane_control_v1.guard_grant() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE a newapi_funded_lane_control_v1.accounts%ROWTYPE; p public.billing_account_admission_policies%ROWTYPE;
 intent newapi_funded_lane_control_v1.transfer_intents%ROWTYPE; used_pending bigint; used_quota numeric; used_count integer;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF ROW(OLD.max_pending,OLD.max_reserved_quota) IS DISTINCT FROM ROW(NEW.max_pending,NEW.max_reserved_quota) THEN
   RAISE EXCEPTION 'funded lane allocated caps are immutable' USING ERRCODE='23514';
  END IF;
  RETURN NEW;
 END IF;
 SELECT * INTO STRICT intent FROM newapi_funded_lane_control_v1.transfer_intents WHERE prepared_xid=pg_current_xact_id();
 IF ROW(intent.kind,intent.user_id,intent.lane_id,intent.funding_epoch,intent.transfer_id)
 IS DISTINCT FROM ROW('allocation'::text,NEW.user_id,NEW.lane_id,NEW.funding_epoch,NEW.funding_transfer_id) THEN
  RAISE EXCEPTION 'funded lane grant requires original allocation intent' USING ERRCODE='23514';
 END IF;
 -- The low-frequency financial-user lock serializes cap allocations. Requests
 -- never enter this aggregate; they update only their original grant below.
 PERFORM id FROM public.users WHERE id=NEW.user_id FOR UPDATE;
 SELECT * INTO STRICT a FROM newapi_funded_lane_control_v1.accounts WHERE user_id=NEW.user_id FOR SHARE;
 SELECT * INTO STRICT p FROM public.billing_account_admission_policies WHERE user_id=NEW.user_id;
 IF NOT a.enabled OR NOT p.enabled OR ROW(a.policy_revision,a.max_pending,a.max_reserved_quota)
 IS DISTINCT FROM ROW(p.revision,p.max_pending,p.max_reserved_quota) THEN
  RAISE EXCEPTION 'funded account policy changed' USING ERRCODE='23514';
 END IF;
 SELECT coalesce(sum(max_pending),0),coalesce(sum(max_reserved_quota),0),count(*) INTO used_pending,used_quota,used_count
 FROM public.billing_lane_grants_v1 WHERE user_id=NEW.user_id AND phase<>'drained';
 IF used_pending+intent.max_pending>a.max_pending OR used_quota+intent.max_reserved_quota>a.max_reserved_quota OR used_count>=64 THEN
  RAISE EXCEPTION 'funded account allocated cap exhausted' USING ERRCODE='23514',CONSTRAINT='funded_lane_runtime_account_caps_v1';
 END IF;
 NEW.max_pending:=intent.max_pending;NEW.max_reserved_quota:=intent.max_reserved_quota;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_grant_cap_v1 BEFORE INSERT OR UPDATE ON public.billing_lane_grants_v1 FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_grant();

CREATE FUNCTION newapi_funded_lane_control_v1.guard_owner() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
BEGIN
 -- Exact existing owner replays are historical; ON CONFLICT never creates a new owner.
 IF EXISTS(SELECT 1 FROM public.billing_finalizations WHERE request_id=NEW.request_id) THEN RETURN NEW; END IF;
 IF NEW.source<>'lane_paid_v1' THEN
  -- Ordinary claims share the existing user lock with offline enrollment. Lane
  -- requests deliberately never acquire this root lock.
  PERFORM id FROM public.users WHERE id=NEW.user_id FOR UPDATE;
 END IF;
 IF NEW.source<>'lane_paid_v1' AND EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=NEW.user_id AND enabled) THEN
  RAISE EXCEPTION 'funded lane account requires funded owner before any billing action' USING ERRCODE='23514';
 END IF;
 IF NEW.source='lane_paid_v1' AND NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=NEW.user_id AND enabled) THEN
  RAISE EXCEPTION 'funded lane account enrollment absent' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_owner_scope_v1 BEFORE INSERT ON public.billing_finalizations FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_owner();

CREATE FUNCTION newapi_funded_lane_control_v1.stop_credentials(p_user bigint,p_token bigint)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE g record;
BEGIN
 FOR g IN SELECT lane_id,funding_epoch FROM public.billing_lane_grants_v1 WHERE user_id=p_user AND (p_token=0 OR token_id=p_token) AND phase='open' ORDER BY lane_id,funding_epoch LOOP
  PERFORM lane_id FROM public.billing_lane_controls_v1 WHERE lane_id=g.lane_id FOR NO KEY UPDATE;
  UPDATE public.billing_lane_grants_v1 SET phase='stopped' WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch AND phase='open';
 END LOOP;
END $$;

CREATE FUNCTION newapi_funded_lane_control_v1.guard_user_scope() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=OLD.id AND enabled) THEN RETURN COALESCE(NEW,OLD); END IF;
 IF TG_OP='DELETE' THEN
  RAISE EXCEPTION 'disable drained funded account enrollment before deleting user' USING ERRCODE='23514';
 END IF;
 IF ROW(OLD.quota,OLD.quota_paid,OLD.quota_bonus,OLD.quota_reward) IS DISTINCT FROM ROW(NEW.quota,NEW.quota_paid,NEW.quota_bonus,NEW.quota_reward)
 AND NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.transfer_intents WHERE prepared_xid=pg_current_xact_id() AND user_id=OLD.id) THEN
  RAISE EXCEPTION 'funded account root money requires original allocation or return' USING ERRCODE='23514';
 END IF;
 IF ROW(OLD.id,OLD.status,OLD.auth_version,OLD.cache_revision,OLD."group",OLD.deleted_at)
 IS DISTINCT FROM ROW(NEW.id,NEW.status,NEW.auth_version,NEW.cache_revision,NEW."group",NEW.deleted_at) THEN
  PERFORM newapi_funded_lane_control_v1.stop_credentials(OLD.id,0);
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_user_scope_v1 BEFORE UPDATE OR DELETE ON public.users FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_user_scope();

CREATE FUNCTION newapi_funded_lane_control_v1.guard_token_scope() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=OLD.user_id AND enabled) THEN RETURN COALESCE(NEW,OLD); END IF;
 IF TG_OP='DELETE' OR ROW(OLD.id,OLD.user_id,OLD.key,OLD.unlimited_quota) IS DISTINCT FROM ROW(NEW.id,NEW.user_id,NEW.key,NEW.unlimited_quota) THEN
  IF EXISTS(SELECT 1 FROM public.billing_lane_grants_v1 WHERE user_id=OLD.user_id AND token_id=OLD.id AND phase<>'drained')
  OR EXISTS(SELECT 1 FROM public.billing_lane_settlement_events_v1 e WHERE e.user_id=OLD.user_id AND e.token_id=OLD.id AND NOT EXISTS(SELECT 1 FROM public.billing_lane_projection_applied_v1 a WHERE a.request_id=e.request_id)) THEN
   RAISE EXCEPTION 'original finite funded Key must drain before replacement or deletion' USING ERRCODE='23514';
  END IF;
  IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 END IF;
 IF OLD.remain_quota IS DISTINCT FROM NEW.remain_quota AND NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.transfer_intents WHERE prepared_xid=pg_current_xact_id() AND user_id=OLD.user_id) THEN
  RAISE EXCEPTION 'funded Key root budget requires original allocation or return' USING ERRCODE='23514';
 END IF;
 IF ROW(OLD.status,OLD.cache_revision,OLD.expired_time,OLD.model_limits_enabled,OLD.model_limits,OLD.allow_ips,OLD."group",OLD.cross_group_retry,OLD.auto_groups,OLD.smart_routing,OLD.deleted_at)
 IS DISTINCT FROM ROW(NEW.status,NEW.cache_revision,NEW.expired_time,NEW.model_limits_enabled,NEW.model_limits,NEW.allow_ips,NEW."group",NEW.cross_group_retry,NEW.auto_groups,NEW.smart_routing,NEW.deleted_at) THEN
  PERFORM newapi_funded_lane_control_v1.stop_credentials(OLD.user_id,OLD.id);
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_token_scope_v1 BEFORE UPDATE OR DELETE ON public.tokens FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_token_scope();

CREATE FUNCTION newapi_funded_lane_control_v1.check_root_transfer() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE i newapi_funded_lane_control_v1.transfer_intents%ROWTYPE; paid_before bigint;paid_after bigint;key_before bigint;key_after bigint;original_user bigint;original_key bigint;
BEGIN
 IF TG_TABLE_NAME='users' THEN
  IF NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=OLD.id AND enabled) THEN RETURN NEW; END IF;
 ELSE
  IF NOT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=OLD.user_id AND enabled) THEN RETURN NEW; END IF;
 END IF;
 SELECT * INTO STRICT i FROM newapi_funded_lane_control_v1.transfer_intents WHERE prepared_xid=pg_current_xact_id();
 IF i.kind='allocation' THEN
  SELECT t.user_id,t.token_id,t.paid_before,t.paid_after,t.key_remaining_before,t.key_remaining_after INTO STRICT original_user,original_key,paid_before,paid_after,key_before,key_after
  FROM public.billing_lane_transfers_v1 t WHERE t.transfer_id=i.transfer_id AND t.lane_id=i.lane_id AND t.funding_epoch=i.funding_epoch;
 ELSE
  SELECT t.user_id,t.token_id,t.paid_before,t.paid_after,t.key_remaining_before,t.key_remaining_after INTO STRICT original_user,original_key,paid_before,paid_after,key_before,key_after
  FROM (SELECT z.user_id,z.token_id,z.paid_before,z.paid_after,z.key_remaining_before,z.key_remaining_after,z.return_id,z.lane_id,z.funding_epoch FROM public.billing_lane_returns_v1 z
   UNION ALL SELECT z.user_id,z.token_id,z.paid_before,z.paid_after,z.key_remaining_before,z.key_remaining_after,z.return_id,z.lane_id,z.funding_epoch FROM public.billing_lane_used_returns_v1 z) t
  WHERE t.return_id=i.transfer_id AND t.lane_id=i.lane_id AND t.funding_epoch=i.funding_epoch;
 END IF;
 IF TG_TABLE_NAME='users' THEN
  IF OLD.id<>original_user OR NEW.id<>original_user OR OLD.quota<>paid_before OR NEW.quota<>paid_after
  OR OLD.quota_paid<>paid_before OR NEW.quota_paid<>paid_after OR NEW.quota_bonus<>0 OR NEW.quota_reward<>0 THEN
   RAISE EXCEPTION 'funded root wallet delta differs from original transfer' USING ERRCODE='23514';
  END IF;
 ELSE
  IF OLD.id<>original_key OR NEW.id<>original_key OR OLD.user_id<>original_user OR NEW.user_id<>original_user
  OR OLD.remain_quota<>key_before OR NEW.remain_quota<>key_after OR OLD.used_quota<>NEW.used_quota THEN
   RAISE EXCEPTION 'funded root Key delta differs from original transfer' USING ERRCODE='23514';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER funded_lane_runtime_wallet_receipt_v1 AFTER UPDATE ON public.users
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
 WHEN (ROW(OLD.quota,OLD.quota_paid,OLD.quota_bonus,OLD.quota_reward) IS DISTINCT FROM ROW(NEW.quota,NEW.quota_paid,NEW.quota_bonus,NEW.quota_reward))
 EXECUTE FUNCTION newapi_funded_lane_control_v1.check_root_transfer();
CREATE CONSTRAINT TRIGGER funded_lane_runtime_key_receipt_v1 AFTER UPDATE ON public.tokens
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.remain_quota IS DISTINCT FROM NEW.remain_quota)
 EXECUTE FUNCTION newapi_funded_lane_control_v1.check_root_transfer();

CREATE FUNCTION newapi_funded_lane_control_v1.guard_account_policy() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  PERFORM id FROM public.users WHERE id=OLD.user_id FOR UPDATE;
 ELSE
  PERFORM id FROM public.users WHERE id=NEW.user_id FOR UPDATE;
 END IF;
 IF TG_OP<>'INSERT' AND (EXISTS(SELECT 1 FROM public.billing_lane_grants_v1 WHERE user_id=OLD.user_id AND phase<>'drained')
 OR EXISTS(SELECT 1 FROM public.billing_lane_settlement_events_v1 e WHERE e.user_id=OLD.user_id AND NOT EXISTS(SELECT 1 FROM public.billing_lane_projection_applied_v1 a WHERE a.request_id=e.request_id))) THEN
  RAISE EXCEPTION 'funded account policy requires all original grants drained' USING ERRCODE='23514';
 END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 IF TG_TABLE_NAME='accounts' AND NEW.enabled THEN
  PERFORM id FROM public.users WHERE id=NEW.user_id FOR UPDATE;
  IF NOT EXISTS(SELECT 1 FROM public.billing_account_admission_policies WHERE user_id=NEW.user_id AND enabled AND revision=NEW.policy_revision AND max_pending=NEW.max_pending AND max_reserved_quota=NEW.max_reserved_quota)
   OR EXISTS(SELECT 1 FROM public.billing_finalizations WHERE user_id=NEW.user_id AND source<>'lane_paid_v1' AND state NOT IN('settled','refunded')) THEN
   RAISE EXCEPTION 'funded account enrollment requires current policy and drained ordinary owners' USING ERRCODE='23514';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_account_policy_v1 BEFORE INSERT OR UPDATE OR DELETE ON newapi_funded_lane_control_v1.accounts FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_account_policy();
CREATE TRIGGER funded_lane_runtime_ordinary_policy_v1 BEFORE UPDATE OR DELETE ON public.billing_account_admission_policies FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_account_policy();

CREATE FUNCTION newapi_funded_lane_control_v1.guard_group_policy() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  IF NEW.key<>'GroupConfigVersion' THEN RETURN NEW; END IF;
 ELSIF TG_OP='DELETE' THEN
  IF OLD.key<>'GroupConfigVersion' THEN RETURN OLD; END IF;
 ELSE
  IF OLD.key<>'GroupConfigVersion' AND NEW.key<>'GroupConfigVersion' THEN RETURN NEW; END IF;
 END IF;
 -- Match groupNamespaceAdvisoryLockID even for direct SQL writers. An absent
 -- version option is baseline zero; its first insert must not bypass fencing.
 PERFORM pg_catalog.pg_advisory_xact_lock(20075228210220357::bigint);
 IF EXISTS(SELECT 1 FROM public.billing_lane_grants_v1 WHERE phase<>'drained') THEN
  RAISE EXCEPTION 'funded grants must drain before group authority changes' USING ERRCODE='23514';
 END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_lane_runtime_group_policy_v1 BEFORE INSERT OR UPDATE OR DELETE ON public.options FOR EACH ROW EXECUTE FUNCTION newapi_funded_lane_control_v1.guard_group_policy();
