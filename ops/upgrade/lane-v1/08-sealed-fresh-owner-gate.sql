-- Sealed follow-up after 06; never executed by application startup.
-- This is NOT proof of input worst-case estimation or an owner/grant CAS
-- commit witness. Those independent runtime gates are still missing; all
-- source/table seals remain. Do not treat this trigger as activation approval.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE OR REPLACE FUNCTION public.guard_billing_lane_new_owner_v1() RETURNS trigger LANGUAGE plpgsql VOLATILE
SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE; owner_count bigint;
BEGIN
 -- AFTER INSERT only: an ON CONFLICT exact replay never re-enters these
 -- current-liveness checks or acquires a conflicting parent lock.
 IF NEW.state<>'lane_held_v1' OR NEW.actual_quota<>0 THEN
  RAISE EXCEPTION 'new lane owner must start held with zero actual usage' USING ERRCODE='23514';
 END IF;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1
  WHERE lane_id=NEW.lane_id_v1 AND funding_epoch=NEW.lane_epoch_v1 FOR NO KEY UPDATE;
 IF g.phase<>'open' OR g.lease_expires_at<=floor(extract(epoch FROM clock_timestamp()))::bigint
    OR NEW.source_held<1 OR NEW.source_held>g.paid_available OR NEW.source_held>g.key_available THEN
  RAISE EXCEPTION 'fresh lane owner requires live original grant with available cap' USING ERRCODE='23514';
 END IF;
 -- The bounded close proof retains at most 4096 original owners per grant.
 -- Cancelled/settled owners still consume history capacity; releasing their
 -- money cannot release their identity. This AFTER INSERT read includes NEW.
 -- Read the complete history after the same grant lock that serializes every
 -- fresh owner. A concurrent waiter must see the preceding committed insert;
 -- a caller snapshot or an RLS-filtered count cannot establish capacity.
 IF current_setting('transaction_isolation')<>'read committed' THEN
  RAISE EXCEPTION 'lane owner capacity requires read committed inventory' USING ERRCODE='23514';
 END IF;
 SELECT count(*) INTO owner_count FROM (
  SELECT 1 FROM public.billing_finalizations
   WHERE lane_id_v1=NEW.lane_id_v1 AND lane_epoch_v1=NEW.lane_epoch_v1 LIMIT 4097
 ) AS bounded_owners;
 IF owner_count>4096 THEN
  RAISE EXCEPTION 'lane grant request history is full; drain and rotate the original grant'
   USING ERRCODE='23514', SCHEMA='public', TABLE='billing_finalizations', CONSTRAINT='billing_lane_owner_capacity_v1';
 END IF;
 IF owner_count<1 THEN
  RAISE EXCEPTION 'fresh lane owner absent from complete grant inventory' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
COMMIT;
