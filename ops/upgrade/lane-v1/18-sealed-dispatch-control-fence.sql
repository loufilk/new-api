-- Sealed companion after 01,02,05,08. No runtime migration or seal removal.
-- Separate dispatch lifetime from the grant's frequently updated money row.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';

CREATE OR REPLACE FUNCTION public.guard_billing_lane_dispatch_control_v1()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE c public.billing_lane_controls_v1%ROWTYPE;
BEGIN
 -- Participating stop/drain writers take this lock BEFORE the grant. A raw
 -- phase UPDATE already owns the grant row; NOWAIT rejects that reverse order
 -- while a dispatcher is active, instead of deadlocking against a sender.
 SELECT * INTO STRICT c FROM public.billing_lane_controls_v1
 WHERE lane_id=OLD.lane_id FOR NO KEY UPDATE NOWAIT;
 IF c.last_epoch<>OLD.funding_epoch OR c.last_generation<>OLD.holder_generation
    OR ROW(c.user_id,c.token_id,c.token_fingerprint)
      IS DISTINCT FROM ROW(OLD.user_id,OLD.token_id,OLD.token_fingerprint) THEN
  RAISE EXCEPTION 'lane phase change requires its current original dispatch control' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS billing_lane_grants_v1_dispatch_control ON public.billing_lane_grants_v1;
CREATE TRIGGER billing_lane_grants_v1_dispatch_control BEFORE UPDATE ON public.billing_lane_grants_v1
 FOR EACH ROW WHEN (OLD.phase IS DISTINCT FROM NEW.phase)
 EXECUTE FUNCTION public.guard_billing_lane_dispatch_control_v1();

CREATE OR REPLACE FUNCTION public.lock_lane_dispatch_control_v1(p_lane text, p_epoch bigint, p_generation bigint)
RETURNS public.billing_lane_controls_v1 LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE c public.billing_lane_controls_v1%ROWTYPE;
BEGIN
 -- A sender cannot silently use this contract against the older schema or a
 -- disabled phase guard. Existing CHECK(false) seals remain untouched.
 IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='public.billing_lane_grants_v1'::regclass
   AND tgname='billing_lane_grants_v1_dispatch_control' AND tgtype=19
   AND tgenabled IN ('O','A') AND NOT tgisinternal
   AND tgfoid='public.guard_billing_lane_dispatch_control_v1()'::regprocedure) THEN
  RAISE EXCEPTION 'lane final dispatch control guard is unavailable' USING ERRCODE='23514';
 END IF;
 SELECT * INTO STRICT c FROM public.billing_lane_controls_v1 WHERE lane_id=p_lane FOR SHARE;
 IF p_epoch<=0 OR p_generation<=0 OR c.last_epoch<>p_epoch OR c.last_generation<>p_generation THEN
  RAISE EXCEPTION 'lane final dispatch requires the current original generation' USING ERRCODE='23514';
 END IF;
 RETURN c;
END $$;
COMMIT;
