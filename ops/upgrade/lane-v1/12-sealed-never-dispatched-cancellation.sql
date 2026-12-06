-- Review-only, fresh isolated schema after 01..10. No activation/migration.
-- A cancellation event is NOT a charge or a root wallet/Key credit.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_cancellation_events_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_finalizations(request_id),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL, holder_generation bigint NOT NULL,
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 quote_digest varchar(64) NOT NULL CHECK(quote_digest ~ '^[a-f0-9]{64}$'),
 reserved_quota bigint NOT NULL CHECK(reserved_quota BETWEEN 1 AND 2147483647),
 paid_available_before bigint NOT NULL CHECK(paid_available_before BETWEEN 0 AND 2147483647),
 paid_available_after bigint NOT NULL CHECK(paid_available_after BETWEEN 0 AND 2147483647),
 key_available_before bigint NOT NULL CHECK(key_available_before BETWEEN 0 AND 2147483647),
 key_available_after bigint NOT NULL CHECK(key_available_after BETWEEN 0 AND 2147483647),
 held_before bigint NOT NULL CHECK(held_before BETWEEN reserved_quota AND 2147483647),
 held_after bigint NOT NULL CHECK(held_after BETWEEN 0 AND 2147483647),
 spent_before bigint NOT NULL CHECK(spent_before BETWEEN 0 AND 2147483647),
 spent_after bigint NOT NULL CHECK(spent_after=spent_before),
 open_before bigint NOT NULL CHECK(open_before BETWEEN 1 AND 2147483647),
 open_after bigint NOT NULL CHECK(open_after BETWEEN 0 AND 2147483647),
 -- Zero-cost release has no monotone spent offset. Independently prohibit
 -- two cancellation receipts from claiming a single transaction's delta.
 prepared_xid xid8 NOT NULL UNIQUE DEFAULT pg_current_xact_id(),
 CHECK(paid_available_after=paid_available_before+reserved_quota
  AND key_available_after=key_available_before+reserved_quota
  AND held_after=held_before-reserved_quota AND open_after=open_before-1),
 FOREIGN KEY(lane_id,funding_epoch) REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch),
 CONSTRAINT billing_lane_cancellation_events_v1_sealed CHECK(false)
);
CREATE FUNCTION public.reject_lane_cancellation_event_rewrite_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'retained lane cancellation event is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_cancellation_events_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_cancellation_events_v1
 FOR EACH ROW EXECUTE FUNCTION public.reject_lane_cancellation_event_rewrite_v1();

CREATE FUNCTION public.check_lane_cancellation_event_prepared_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE; g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 -- Shared terminal latch forbids mixing distinct settle/cancel owners.
 PERFORM public.bind_lane_settlement_request_v1(NEW.request_id);
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id FOR UPDATE;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=o.lane_id_v1 AND funding_epoch=o.lane_epoch_v1 FOR NO KEY UPDATE;
 IF NEW.prepared_xid<>pg_current_xact_id() OR o.source<>'lane_paid_v1' OR o.state<>'lane_held_v1' OR o.actual_quota<>0
    OR ROW(o.lane_id_v1,o.lane_epoch_v1,o.lane_generation_v1,o.user_id,o.token_id,o.source_held)
      IS DISTINCT FROM ROW(NEW.lane_id,NEW.funding_epoch,NEW.holder_generation,NEW.user_id,NEW.token_id,NEW.reserved_quota)
    OR g.phase NOT IN ('open','stopped') OR g.holder_generation<>o.lane_generation_v1
    OR EXISTS(SELECT 1 FROM public.billing_lane_usage_evidence_v1 WHERE request_id=NEW.request_id)
    OR EXISTS(SELECT 1 FROM public.billing_lane_settlement_events_v1 WHERE request_id=NEW.request_id)
    OR ROW(g.paid_available,g.key_available,g.held,g.spent,g.open_requests)
      IS DISTINCT FROM ROW(NEW.paid_available_before,NEW.key_available_before,NEW.held_before,NEW.spent_before,NEW.open_before) THEN
  RAISE EXCEPTION 'lane cancellation requires original never-dispatched owner and exact pre-state' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_cancellation_event_prepare_v1 BEFORE INSERT ON public.billing_lane_cancellation_events_v1
 FOR EACH ROW EXECUTE FUNCTION public.check_lane_cancellation_event_prepared_v1();

CREATE FUNCTION public.check_lane_cancellation_owner_post_state_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE e public.billing_lane_cancellation_events_v1%ROWTYPE; g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT e FROM public.billing_lane_cancellation_events_v1 WHERE request_id=NEW.request_id;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id_v1 AND funding_epoch=NEW.lane_epoch_v1 FOR NO KEY UPDATE;
 IF OLD.state<>'lane_held_v1' OR e.prepared_xid<>pg_current_xact_id() OR NEW.actual_quota<>0
    OR ROW(e.lane_id,e.funding_epoch,e.holder_generation,e.user_id,e.token_id,e.reserved_quota)
      IS DISTINCT FROM ROW(NEW.lane_id_v1,NEW.lane_epoch_v1,NEW.lane_generation_v1,NEW.user_id,NEW.token_id,NEW.source_held)
    OR g.holder_generation<>NEW.lane_generation_v1 OR g.phase NOT IN ('open','stopped')
    OR ROW(g.paid_available,g.key_available,g.held,g.spent,g.open_requests)
      IS DISTINCT FROM ROW(e.paid_available_after,e.key_available_after,e.held_after,e.spent_after,e.open_after) THEN
  RAISE EXCEPTION 'lane cancellation requires its same-transaction receipt and applied original grant delta' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_cancellation_owner_post_state_v1 BEFORE UPDATE ON public.billing_finalizations
 FOR EACH ROW WHEN (NEW.source='lane_paid_v1' AND OLD.state<>'lane_refunded_v1' AND NEW.state='lane_refunded_v1')
 EXECUTE FUNCTION public.check_lane_cancellation_owner_post_state_v1();
CREATE FUNCTION public.check_lane_cancellation_event_terminal_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE;
BEGIN
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id;
 IF o.source<>'lane_paid_v1' OR o.state<>'lane_refunded_v1' OR o.actual_quota<>0 THEN
  RAISE EXCEPTION 'lane cancellation receipt cannot commit without its original refunded owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER billing_lane_cancellation_event_terminal_v1 AFTER INSERT ON public.billing_lane_cancellation_events_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.check_lane_cancellation_event_terminal_v1();
COMMIT;
