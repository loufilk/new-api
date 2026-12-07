-- Sealed, never invoked by runtime migration; follows 01,02,05 on isolated lab.
-- Only a full never-used allocation is supported. No lease-expiry refund.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_returns_v1 (
 return_id varchar(64) PRIMARY KEY CHECK(return_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL, holder_generation bigint NOT NULL,
 user_id bigint NOT NULL, token_id bigint NOT NULL, token_fingerprint varchar(64) NOT NULL,
 token_revision bigint NOT NULL, user_auth_version bigint NOT NULL, user_revision bigint NOT NULL,
 funding_transfer_id varchar(64) NOT NULL UNIQUE,
 amount bigint NOT NULL CHECK(amount BETWEEN 1 AND 2147483647),
 paid_before bigint NOT NULL CHECK(paid_before BETWEEN 0 AND 9007199254740991),
 paid_after bigint NOT NULL CHECK(paid_after BETWEEN 0 AND 9007199254740991),
 key_remaining_before bigint NOT NULL CHECK(key_remaining_before BETWEEN 0 AND 9007199254740991),
 key_remaining_after bigint NOT NULL CHECK(key_remaining_after BETWEEN 0 AND 9007199254740991),
 key_used bigint NOT NULL CHECK(key_used BETWEEN 0 AND 9007199254740991),
 ledger_operation_id bigint NOT NULL UNIQUE REFERENCES public.balance_ledger_operations(id),
 UNIQUE(lane_id,funding_epoch),
 CHECK(paid_after-paid_before=amount AND key_remaining_after-key_remaining_before=amount),
 FOREIGN KEY(funding_transfer_id,lane_id,funding_epoch)
 REFERENCES public.billing_lane_transfers_v1(transfer_id,lane_id,funding_epoch),
 FOREIGN KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
             token_revision,user_auth_version,user_revision)
 REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch,holder_generation,user_id,token_id,
              token_fingerprint,token_revision,user_auth_version,user_revision),
 CONSTRAINT billing_lane_returns_v1_sealed CHECK(false)
);
CREATE TRIGGER billing_lane_return_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_returns_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();
-- Receipt and drained counters must agree at the transaction boundary. The
-- adapter can insert the receipt before updating grant; neither alone commits.
CREATE FUNCTION public.guard_billing_lane_unused_return_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id AND funding_epoch=NEW.funding_epoch;
 IF g.phase<>'drained' OR g.spent<>0 OR g.held<>0 OR g.open_requests<>0
    OR g.paid_returned<>NEW.amount OR g.key_returned<>NEW.amount
    OR g.paid_budget<>NEW.amount OR g.key_budget<>NEW.amount
    OR EXISTS(SELECT 1 FROM public.billing_finalizations WHERE lane_id_v1=NEW.lane_id AND lane_epoch_v1=NEW.funding_epoch) THEN
  RAISE EXCEPTION 'unused lane return must reconcile exact never-used grant' USING ERRCODE='23514';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM public.balance_ledger_operations o JOIN public.balance_ledger l ON l.operation_id=o.id
   WHERE o.id=NEW.ledger_operation_id AND o.user_id=NEW.user_id AND o.operation='credit'
    AND o.idempotency_key='lane:unused-return:v1:'||NEW.return_id
    AND l.user_id=NEW.user_id AND l.account='paid' AND l.delta=NEW.amount
    AND l.balance_before=NEW.paid_before AND l.balance_after=NEW.paid_after
    AND l.reason='lane_unused_return_v1' AND l.reference_type='lane_unused_return' AND l.reference_id=NEW.return_id AND l.request_id='')
    OR (SELECT count(*) FROM public.balance_ledger WHERE operation_id=NEW.ledger_operation_id)<>1 THEN
  RAISE EXCEPTION 'lane return credit evidence mismatch' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER billing_lane_unused_return_v1_reconciled AFTER INSERT ON public.billing_lane_returns_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_unused_return_v1();


-- Reverse implication: a drained grant cannot commit without its exact
-- original funding and return receipts. This deliberately forbids general
-- spent-grant drain in this sealed first adapter.
CREATE FUNCTION public.guard_billing_lane_drained_receipt_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE; r public.billing_lane_returns_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id AND funding_epoch=NEW.funding_epoch;
 IF g.phase='drained' THEN
  SELECT * INTO STRICT r FROM public.billing_lane_returns_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch;
  IF r.funding_transfer_id<>g.funding_transfer_id OR r.amount<>g.paid_budget OR r.amount<>g.key_budget
     OR r.amount<>g.paid_returned OR r.amount<>g.key_returned OR g.spent<>0
     OR EXISTS(SELECT 1 FROM public.billing_finalizations WHERE lane_id_v1=g.lane_id AND lane_epoch_v1=g.funding_epoch) THEN
   RAISE EXCEPTION 'drained unused grant requires original exact return receipt' USING ERRCODE='23514';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER billing_lane_drained_receipt_v1_reconciled AFTER INSERT OR UPDATE ON public.billing_lane_grants_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.phase='drained') EXECUTE FUNCTION public.guard_billing_lane_drained_receipt_v1();

-- Only the winning new owner INSERT runs this trigger, not ON CONFLICT replay.
-- It serializes with stop/return even though FK KEY SHARE alone would not.
CREATE FUNCTION public.guard_billing_lane_new_owner_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id_v1 AND funding_epoch=NEW.lane_epoch_v1 FOR NO KEY UPDATE;
 IF g.phase<>'open' OR g.lease_expires_at<=floor(extract(epoch FROM clock_timestamp()))::bigint THEN
  RAISE EXCEPTION 'fresh lane owner requires live original grant' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_fresh_owner_v1_live AFTER INSERT ON public.billing_finalizations
 FOR EACH ROW WHEN (NEW.source='lane_paid_v1') EXECUTE FUNCTION public.guard_billing_lane_new_owner_v1();

-- Bound the no-owner proof without scanning historical ordinary requests.
-- This offline artifact is NOT a production index migration; production sizing
-- and CREATE INDEX CONCURRENTLY require a separately reviewed rollout.
CREATE INDEX billing_finalizations_lane_v1_epoch ON public.billing_finalizations(lane_id_v1,lane_epoch_v1)
 WHERE lane_id_v1 IS NOT NULL;
COMMIT;
