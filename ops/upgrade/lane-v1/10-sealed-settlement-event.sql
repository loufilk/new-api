-- Offline review only after 01..09. Never activate or consume events here.
-- Per-request PK and parent locks: no scan of epoch history on the hot path.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_settlement_events_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_lane_usage_evidence_v1(request_id),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL, holder_generation bigint NOT NULL,
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 channel_id bigint NOT NULL CHECK(channel_id>0),
 quote_digest varchar(64) NOT NULL CHECK(quote_digest ~ '^[a-f0-9]{64}$'),
 reserved_quota bigint NOT NULL CHECK(reserved_quota BETWEEN 1 AND 2147483647),
 actual_quota bigint NOT NULL CHECK(actual_quota BETWEEN 1 AND reserved_quota),
 prompt_tokens bigint NOT NULL CHECK(prompt_tokens BETWEEN 1 AND 2147483647),
 completion_tokens bigint NOT NULL CHECK(completion_tokens BETWEEN 0 AND 2147483647),
 total_tokens bigint NOT NULL CHECK(total_tokens BETWEEN 1 AND 2147483647 AND total_tokens=prompt_tokens+completion_tokens),
 paid_available_before bigint NOT NULL CHECK(paid_available_before BETWEEN 0 AND 2147483647),
 paid_available_after bigint NOT NULL CHECK(paid_available_after BETWEEN 0 AND 2147483647),
 key_available_before bigint NOT NULL CHECK(key_available_before BETWEEN 0 AND 2147483647),
 key_available_after bigint NOT NULL CHECK(key_available_after BETWEEN 0 AND 2147483647),
 held_before bigint NOT NULL CHECK(held_before BETWEEN reserved_quota AND 2147483647),
 held_after bigint NOT NULL CHECK(held_after BETWEEN 0 AND 2147483647),
 spent_before bigint NOT NULL CHECK(spent_before BETWEEN 0 AND 2147483647),
 spent_after bigint NOT NULL CHECK(spent_after BETWEEN 0 AND 2147483647),
 open_before bigint NOT NULL CHECK(open_before BETWEEN 1 AND 2147483647),
 open_after bigint NOT NULL CHECK(open_after BETWEEN 0 AND 2147483647),
 prepared_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
 CHECK(paid_available_after=paid_available_before+reserved_quota-actual_quota
   AND key_available_after=key_available_before+reserved_quota-actual_quota
   AND held_after=held_before-reserved_quota AND spent_after=spent_before+actual_quota
   AND open_after=open_before-1),
 -- Each strictly positive settlement advances the original grant's
 -- monotone spent offset. Two different owners cannot prepare at the
 -- same offset and claim that one applied delta settled both.
 UNIQUE(lane_id,funding_epoch,spent_before),
 FOREIGN KEY(lane_id,funding_epoch) REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch),
 CONSTRAINT billing_lane_settlement_events_v1_sealed CHECK(false)
);
CREATE FUNCTION public.reject_lane_settlement_event_rewrite_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'retained lane settlement event is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_settlement_events_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_settlement_events_v1
 FOR EACH ROW EXECUTE FUNCTION public.reject_lane_settlement_event_rewrite_v1();

-- A trusted sealed adapter calls this BEFORE its first request-owner lock.
-- Releasing a successful inner savepoint does not clear this transaction-local
-- binding. A failed savepoint rolls back both its new binding and row locks.
-- This is ordering protection, NOT a security boundary against a DB role that
-- can reset settings or disable triggers. No such role is authorized live.
CREATE FUNCTION public.bind_lane_settlement_request_v1(request text) RETURNS void LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE bound text:=current_setting('lane_v1.settlement_request',true);
BEGIN
 IF request IS NULL OR request !~ '^[A-Za-z0-9_-]{1,64}$' OR (coalesce(bound,'')<>'' AND bound<>request) THEN
  RAISE EXCEPTION 'lane settlement accepts one original request per outer transaction' USING ERRCODE='23514';
 END IF;
 PERFORM set_config('lane_v1.settlement_request',request,true);
END $$;

CREATE FUNCTION public.check_lane_settlement_event_prepared_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE; u public.billing_lane_usage_evidence_v1%ROWTYPE;
 g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 PERFORM public.bind_lane_settlement_request_v1(NEW.request_id);
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id FOR UPDATE;
 SELECT * INTO STRICT u FROM public.billing_lane_usage_evidence_v1 WHERE request_id=NEW.request_id;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=o.lane_id_v1 AND funding_epoch=o.lane_epoch_v1 FOR NO KEY UPDATE;
 IF NEW.prepared_xid<>pg_current_xact_id() OR o.source<>'lane_paid_v1' OR o.state<>'lane_observed_v1'
    OR ROW(o.lane_id_v1,o.lane_epoch_v1,o.lane_generation_v1) IS DISTINCT FROM ROW(NEW.lane_id,NEW.funding_epoch,NEW.holder_generation)
    OR o.actual_quota<>NEW.actual_quota OR o.source_held<>NEW.reserved_quota OR o.user_id<>NEW.user_id OR o.token_id<>NEW.token_id
    OR (o.lane_quote_v1->>'channel_id')::bigint IS DISTINCT FROM NEW.channel_id
    OR u.review_reason<>'' OR u.rounded_quota_decimal::numeric<>NEW.actual_quota OR u.reserved_quota<>NEW.reserved_quota OR u.quote_digest<>NEW.quote_digest
    OR ROW(u.prompt_tokens,u.completion_tokens,u.total_tokens) IS DISTINCT FROM ROW(NEW.prompt_tokens,NEW.completion_tokens,NEW.total_tokens)
    OR g.phase NOT IN ('open','stopped') OR g.holder_generation<>o.lane_generation_v1
    OR ROW(g.paid_available,g.key_available,g.held,g.spent,g.open_requests)
      IS DISTINCT FROM ROW(NEW.paid_available_before,NEW.key_available_before,NEW.held_before,NEW.spent_before,NEW.open_before) THEN
  RAISE EXCEPTION 'lane settlement requires positive original observed evidence and exact pre-state' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_settlement_event_prepare_v1 BEFORE INSERT ON public.billing_lane_settlement_events_v1
 FOR EACH ROW EXECUTE FUNCTION public.check_lane_settlement_event_prepared_v1();

CREATE FUNCTION public.check_lane_settlement_owner_post_state_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE e public.billing_lane_settlement_events_v1%ROWTYPE; g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT e FROM public.billing_lane_settlement_events_v1 WHERE request_id=NEW.request_id;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id_v1 AND funding_epoch=NEW.lane_epoch_v1 FOR NO KEY UPDATE;
 IF OLD.state<>'lane_observed_v1' OR e.prepared_xid<>pg_current_xact_id() OR e.actual_quota<>NEW.actual_quota
    OR ROW(e.lane_id,e.funding_epoch,e.holder_generation) IS DISTINCT FROM ROW(NEW.lane_id_v1,NEW.lane_epoch_v1,NEW.lane_generation_v1)
    OR g.holder_generation<>NEW.lane_generation_v1 OR g.phase NOT IN ('open','stopped')
    OR ROW(g.paid_available,g.key_available,g.held,g.spent,g.open_requests)
      IS DISTINCT FROM ROW(e.paid_available_after,e.key_available_after,e.held_after,e.spent_after,e.open_after) THEN
  RAISE EXCEPTION 'lane settled owner requires same-transaction event and applied original grant delta' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_settlement_owner_post_state_v1 BEFORE UPDATE ON public.billing_finalizations
 FOR EACH ROW WHEN (NEW.source='lane_paid_v1' AND OLD.state<>'lane_settled_v1' AND NEW.state='lane_settled_v1')
 EXECUTE FUNCTION public.check_lane_settlement_owner_post_state_v1();

-- Prepared event alone may not commit. Exactly one original request may
-- settle in one outer transaction. Do not batch the owner->grant helper: a
-- second owner acquired while retaining the first grant can deadlock. The
-- synchronous trigger still validates that request's exact applied snapshot.
CREATE FUNCTION public.check_lane_settlement_event_terminal_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE;
BEGIN
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id;
 IF o.source<>'lane_paid_v1' OR o.state<>'lane_settled_v1' OR o.actual_quota<>NEW.actual_quota THEN
  RAISE EXCEPTION 'lane settlement event cannot commit without its original terminal owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER billing_lane_settlement_event_terminal_v1 AFTER INSERT ON public.billing_lane_settlement_events_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.check_lane_settlement_event_terminal_v1();
COMMIT;
