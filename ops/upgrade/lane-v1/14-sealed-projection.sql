-- REVIEW ONLY. Optional isolated statistics consumer schema after 01..10.
-- No source-event trigger, settlement hook, automatic migration, worker,
-- financial write or unseal. Roll back fixture DDL during source regression.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_projection_pending_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_lane_settlement_events_v1(request_id),
 enqueued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CONSTRAINT billing_lane_projection_pending_v1_sealed CHECK(false)
);
CREATE INDEX billing_lane_projection_pending_v1_order
 ON public.billing_lane_projection_pending_v1(enqueued_at,request_id);

-- One serialization point for discovery only. These bounds are scan progress,
-- not commit order. A closed sweep clears both bounds and a new one starts at
-- the beginning, including any late IDs that previously were not visible.
CREATE TABLE public.billing_lane_projection_sweep_v1 (
 slot smallint PRIMARY KEY CHECK(slot=1),
 round_high_id varchar(64) NOT NULL DEFAULT '',
 after_request_id varchar(64) NOT NULL DEFAULT '',
 CHECK((round_high_id='' AND after_request_id='') OR
   (round_high_id ~ '^[A-Za-z0-9_-]{1,64}$' AND after_request_id ~ '^[A-Za-z0-9_-]{1,64}$'
    AND after_request_id<round_high_id)),
 CONSTRAINT billing_lane_projection_sweep_v1_sealed CHECK(false)
);

CREATE TABLE public.billing_lane_projection_applied_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_lane_settlement_events_v1(request_id),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL CHECK(funding_epoch>0),
 holder_generation bigint NOT NULL CHECK(holder_generation>0),
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 channel_id bigint NOT NULL CHECK(channel_id>0),
 actual_quota bigint NOT NULL CHECK(actual_quota BETWEEN 1 AND 2147483647),
 prompt_tokens bigint NOT NULL CHECK(prompt_tokens BETWEEN 1 AND 2147483647),
 completion_tokens bigint NOT NULL CHECK(completion_tokens BETWEEN 0 AND 2147483647),
 total_tokens bigint NOT NULL CHECK(total_tokens BETWEEN 1 AND 2147483647 AND total_tokens=prompt_tokens+completion_tokens),
 event_hash varchar(64) NOT NULL CHECK(event_hash ~ '^[a-f0-9]{64}$'),
 CONSTRAINT billing_lane_projection_applied_v1_sealed CHECK(false)
);
CREATE FUNCTION public.reject_lane_projection_receipt_rewrite_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'lane statistics receipt is retained and immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_projection_applied_v1_immutable
 BEFORE UPDATE OR DELETE ON public.billing_lane_projection_applied_v1
 FOR EACH ROW EXECUTE FUNCTION public.reject_lane_projection_receipt_rewrite_v1();

CREATE TABLE public.billing_lane_projection_totals_v1 (
 lane_id text NOT NULL, funding_epoch bigint NOT NULL CHECK(funding_epoch>0),
 holder_generation bigint NOT NULL CHECK(holder_generation>0),
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 channel_id bigint NOT NULL CHECK(channel_id>0),
 request_count bigint NOT NULL CHECK(request_count>0),
 total_quota bigint NOT NULL CHECK(total_quota>0),
 prompt_tokens bigint NOT NULL CHECK(prompt_tokens>0),
 completion_tokens bigint NOT NULL CHECK(completion_tokens>=0),
 total_tokens bigint NOT NULL CHECK(total_tokens=prompt_tokens+completion_tokens),
 PRIMARY KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,channel_id),
 CONSTRAINT billing_lane_projection_totals_v1_sealed CHECK(false)
);

-- Only snapshot committed events, never an event prepared earlier in this
-- transaction. This protects the pure Tx fixture seam as well as the outer
-- store facade. It does not grant privileges or defend against a DB superuser.
CREATE FUNCTION public.check_lane_projection_receipt_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE e public.billing_lane_settlement_events_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT e FROM public.billing_lane_settlement_events_v1 WHERE request_id=NEW.request_id;
 IF e.prepared_xid=pg_current_xact_id()
   OR ROW(e.lane_id,e.funding_epoch,e.holder_generation,e.user_id,e.token_id,e.channel_id,e.actual_quota,e.prompt_tokens,e.completion_tokens,e.total_tokens)
    IS DISTINCT FROM ROW(NEW.lane_id,NEW.funding_epoch,NEW.holder_generation,NEW.user_id,NEW.token_id,NEW.channel_id,NEW.actual_quota,NEW.prompt_tokens,NEW.completion_tokens,NEW.total_tokens) THEN
  RAISE EXCEPTION 'lane projection needs exact committed settlement event' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_projection_applied_v1_exact_event BEFORE INSERT ON public.billing_lane_projection_applied_v1
 FOR EACH ROW EXECUTE FUNCTION public.check_lane_projection_receipt_v1();
COMMIT;
