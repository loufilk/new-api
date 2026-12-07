-- Isolated sealed contract after 01,02,05,06,08,09,10,12.
-- No runtime migration, role grant, or CHECK(false) removal. Repeatable DDL.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';

CREATE TABLE IF NOT EXISTS public.billing_lane_used_returns_v1 (
 return_id varchar(64) PRIMARY KEY CHECK(return_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL, holder_generation bigint NOT NULL,
 user_id bigint NOT NULL, token_id bigint NOT NULL, token_fingerprint varchar(64) NOT NULL,
 token_revision bigint NOT NULL, user_auth_version bigint NOT NULL, user_revision bigint NOT NULL,
 funding_transfer_id varchar(64) NOT NULL UNIQUE,
 amount bigint NOT NULL CHECK(amount BETWEEN 0 AND 2147483647),
 spent bigint NOT NULL CHECK(spent BETWEEN 0 AND 2147483647),
 settled_requests bigint NOT NULL CHECK(settled_requests BETWEEN 0 AND 4096),
 cancelled_requests bigint NOT NULL CHECK(cancelled_requests BETWEEN 0 AND 4096),
 inventory_digest varchar(64) NOT NULL CHECK(inventory_digest ~ '^[a-f0-9]{64}$'),
 paid_before bigint NOT NULL CHECK(paid_before BETWEEN 0 AND 9007199254740991),
 paid_after bigint NOT NULL CHECK(paid_after BETWEEN 0 AND 9007199254740991),
 key_remaining_before bigint NOT NULL CHECK(key_remaining_before BETWEEN 0 AND 9007199254740991),
 key_remaining_after bigint NOT NULL CHECK(key_remaining_after BETWEEN 0 AND 9007199254740991),
 key_used bigint NOT NULL CHECK(key_used BETWEEN 0 AND 9007199254740991),
 ledger_operation_id bigint UNIQUE REFERENCES public.balance_ledger_operations(id),
 prepared_xid xid8 NOT NULL UNIQUE DEFAULT pg_current_xact_id(),
 UNIQUE(lane_id,funding_epoch),
 CHECK(settled_requests+cancelled_requests BETWEEN 1 AND 4096),
 CHECK(paid_after-paid_before=amount AND key_remaining_after-key_remaining_before=amount),
 CHECK((amount=0 AND ledger_operation_id IS NULL) OR (amount>0 AND ledger_operation_id IS NOT NULL)),
 FOREIGN KEY(funding_transfer_id,lane_id,funding_epoch)
 REFERENCES public.billing_lane_transfers_v1(transfer_id,lane_id,funding_epoch),
 FOREIGN KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
             token_revision,user_auth_version,user_revision)
 REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch,holder_generation,user_id,token_id,
              token_fingerprint,token_revision,user_auth_version,user_revision),
 CONSTRAINT billing_lane_used_returns_v1_sealed CHECK(false)
);

DROP TRIGGER IF EXISTS billing_lane_used_return_v1_immutable ON public.billing_lane_used_returns_v1;
CREATE TRIGGER billing_lane_used_return_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_used_returns_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();

CREATE OR REPLACE FUNCTION public.check_lane_used_return_prepared_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE; owner_count bigint; settled_count bigint; cancelled_count bigint;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1
 WHERE lane_id=NEW.lane_id AND funding_epoch=NEW.funding_epoch FOR NO KEY UPDATE;
 IF NEW.prepared_xid<>pg_current_xact_id() OR g.phase<>'stopped' OR g.held<>0 OR g.open_requests<>0
    OR g.paid_returned<>0 OR g.key_returned<>0 OR g.paid_available<>NEW.amount OR g.key_available<>NEW.amount
    OR g.spent<>NEW.spent OR g.paid_budget<>NEW.amount+NEW.spent OR g.key_budget<>NEW.amount+NEW.spent
    OR ROW(g.holder_generation,g.user_id,g.token_id,g.token_fingerprint,g.token_revision,g.user_auth_version,g.user_revision,g.funding_transfer_id)
      IS DISTINCT FROM ROW(NEW.holder_generation,NEW.user_id,NEW.token_id,NEW.token_fingerprint,NEW.token_revision,NEW.user_auth_version,NEW.user_revision,NEW.funding_transfer_id)
    OR NOT EXISTS(SELECT 1 FROM public.billing_lane_controls_v1 c WHERE c.lane_id=g.lane_id
      AND c.last_epoch=g.funding_epoch AND c.last_generation=g.holder_generation)
    OR EXISTS(SELECT 1 FROM public.billing_lane_returns_v1 r WHERE r.lane_id=g.lane_id AND r.funding_epoch=g.funding_epoch) THEN
  RAISE EXCEPTION 'used lane close requires current stopped reconciled allocation' USING ERRCODE='23514';
 END IF;

 SELECT count(*), count(*) FILTER(WHERE state='lane_settled_v1'), count(*) FILTER(WHERE state='lane_refunded_v1')
 INTO owner_count,settled_count,cancelled_count FROM public.billing_finalizations
 WHERE lane_id_v1=g.lane_id AND lane_epoch_v1=g.funding_epoch;
 IF owner_count<>NEW.settled_requests+NEW.cancelled_requests OR settled_count<>NEW.settled_requests
    OR cancelled_count<>NEW.cancelled_requests OR owner_count NOT BETWEEN 1 AND 4096
    OR EXISTS(SELECT 1 FROM public.billing_finalizations o
      LEFT JOIN public.billing_lane_settlement_events_v1 e ON e.request_id=o.request_id
      LEFT JOIN public.billing_lane_cancellation_events_v1 c ON c.request_id=o.request_id
      LEFT JOIN public.billing_lane_usage_evidence_v1 u ON u.request_id=o.request_id
      WHERE o.lane_id_v1=g.lane_id AND o.lane_epoch_v1=g.funding_epoch AND (
       o.source<>'lane_paid_v1' OR o.state NOT IN ('lane_settled_v1','lane_refunded_v1')
       OR ROW(o.user_id,o.token_id,o.token_fingerprint,o.lane_generation_v1,o.lane_token_revision_v1,o.lane_user_auth_version_v1,o.lane_user_revision_v1)
         IS DISTINCT FROM ROW(g.user_id,g.token_id,g.token_fingerprint,g.holder_generation,g.token_revision,g.user_auth_version,g.user_revision)
       OR (o.state='lane_settled_v1' AND (e.request_id IS NULL OR u.request_id IS NULL OR c.request_id IS NOT NULL
         OR e.actual_quota<>o.actual_quota OR e.reserved_quota<>o.source_held OR e.prepared_xid=pg_current_xact_id()
         OR ROW(e.lane_id,e.funding_epoch,e.holder_generation,e.user_id,e.token_id)
           IS DISTINCT FROM ROW(g.lane_id,g.funding_epoch,g.holder_generation,g.user_id,g.token_id)))
       OR (o.state='lane_refunded_v1' AND (c.request_id IS NULL OR u.request_id IS NOT NULL OR e.request_id IS NOT NULL
         OR o.actual_quota<>0 OR c.reserved_quota<>o.source_held OR c.prepared_xid=pg_current_xact_id()
         OR ROW(c.lane_id,c.funding_epoch,c.holder_generation,c.user_id,c.token_id)
           IS DISTINCT FROM ROW(g.lane_id,g.funding_epoch,g.holder_generation,g.user_id,g.token_id)))))
    OR (SELECT count(*) FROM public.billing_lane_settlement_events_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch)<>settled_count
    OR (SELECT count(*) FROM public.billing_lane_cancellation_events_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch)<>cancelled_count
    OR (SELECT coalesce(sum(actual_quota),0) FROM public.billing_lane_settlement_events_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch)<>g.spent
    OR EXISTS(SELECT 1 FROM public.balance_ledger l JOIN public.billing_finalizations o
      ON l.request_id=o.request_id OR (l.reference_type='relay' AND l.reference_id=o.request_id)
      WHERE o.lane_id_v1=g.lane_id AND o.lane_epoch_v1=g.funding_epoch) THEN
  RAISE EXCEPTION 'used lane close requires every committed original terminal owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS billing_lane_used_return_v1_prepare ON public.billing_lane_used_returns_v1;
CREATE TRIGGER billing_lane_used_return_v1_prepare BEFORE INSERT ON public.billing_lane_used_returns_v1
 FOR EACH ROW EXECUTE FUNCTION public.check_lane_used_return_prepared_v1();

CREATE OR REPLACE FUNCTION public.check_lane_used_return_committed_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id AND funding_epoch=NEW.funding_epoch;
 IF g.phase<>'drained' OR g.held<>0 OR g.open_requests<>0 OR g.paid_available<>0 OR g.key_available<>0
    OR g.spent<>NEW.spent OR g.paid_returned<>NEW.amount OR g.key_returned<>NEW.amount
    OR g.funding_transfer_id<>NEW.funding_transfer_id THEN
  RAISE EXCEPTION 'used return receipt requires its exact drained allocation' USING ERRCODE='23514';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM public.users u JOIN public.tokens k ON k.user_id=u.id
   WHERE u.id=NEW.user_id AND k.id=NEW.token_id AND k.unlimited_quota IS FALSE
    AND u.quota_paid=NEW.paid_after AND u.quota=u.quota_paid AND u.quota_bonus=0 AND u.quota_reward=0
    AND k.remain_quota=NEW.key_remaining_after AND k.used_quota=NEW.key_used) THEN
  RAISE EXCEPTION 'used return original wallet and finite Key deltas mismatch' USING ERRCODE='23514';
 END IF;
 IF NEW.amount=0 THEN
  IF NEW.ledger_operation_id IS NOT NULL
     OR EXISTS(SELECT 1 FROM public.balance_ledger_operations WHERE idempotency_key='lane:used-return:v1:'||NEW.return_id)
     OR EXISTS(SELECT 1 FROM public.balance_ledger WHERE idempotency_key='lane:used-return:v1:'||NEW.return_id
       OR (reference_type='lane_used_return' AND reference_id=NEW.return_id)) THEN
   RAISE EXCEPTION 'zero remainder close cannot create a wallet operation' USING ERRCODE='23514';
  END IF;
 ELSE
  IF NOT EXISTS(SELECT 1 FROM public.balance_ledger_operations o JOIN public.balance_ledger l ON l.operation_id=o.id
    WHERE o.id=NEW.ledger_operation_id AND o.user_id=NEW.user_id AND o.operation='credit'
     AND o.idempotency_key='lane:used-return:v1:'||NEW.return_id
     AND o.total_before=NEW.paid_before AND o.total_after=NEW.paid_after
     AND l.idempotency_key=o.idempotency_key AND l.user_id=NEW.user_id AND l.account='paid' AND l.delta=NEW.amount
     AND l.balance_before=NEW.paid_before AND l.balance_after=NEW.paid_after
     AND l.total_before=o.total_before AND l.total_after=o.total_after AND l.operator_id=0
     AND l.reason='lane_used_return_v1' AND l.reference_type='lane_used_return' AND l.reference_id=NEW.return_id AND l.request_id='')
     OR (SELECT count(*) FROM public.balance_ledger WHERE operation_id=NEW.ledger_operation_id)<>1 THEN
   RAISE EXCEPTION 'used return original credit evidence mismatch' USING ERRCODE='23514';
  END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS billing_lane_used_return_v1_reconciled ON public.billing_lane_used_returns_v1;
CREATE CONSTRAINT TRIGGER billing_lane_used_return_v1_reconciled AFTER INSERT ON public.billing_lane_used_returns_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.check_lane_used_return_committed_v1();

-- Preserve the original unused-return branch. Used history needs a distinct
-- receipt, including amount=0; a bare drained counter update still cannot commit.
CREATE OR REPLACE FUNCTION public.guard_billing_lane_drained_receipt_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE; r public.billing_lane_returns_v1%ROWTYPE;
        used_r public.billing_lane_used_returns_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1 WHERE lane_id=NEW.lane_id AND funding_epoch=NEW.funding_epoch;
 IF g.phase='drained' THEN
  IF EXISTS(SELECT 1 FROM public.billing_finalizations WHERE lane_id_v1=g.lane_id AND lane_epoch_v1=g.funding_epoch) THEN
   SELECT * INTO STRICT used_r FROM public.billing_lane_used_returns_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch;
   IF used_r.funding_transfer_id<>g.funding_transfer_id OR used_r.spent<>g.spent
      OR used_r.amount<>g.paid_returned OR used_r.amount<>g.key_returned
      OR used_r.amount+used_r.spent<>g.paid_budget OR used_r.amount+used_r.spent<>g.key_budget
      OR EXISTS(SELECT 1 FROM public.billing_lane_returns_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch) THEN
    RAISE EXCEPTION 'drained used grant requires its original exact closure receipt' USING ERRCODE='23514';
   END IF;
  ELSE
   SELECT * INTO STRICT r FROM public.billing_lane_returns_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch;
   IF r.funding_transfer_id<>g.funding_transfer_id OR r.amount<>g.paid_budget OR r.amount<>g.key_budget
      OR r.amount<>g.paid_returned OR r.amount<>g.key_returned OR g.spent<>0
      OR EXISTS(SELECT 1 FROM public.billing_lane_used_returns_v1 WHERE lane_id=g.lane_id AND funding_epoch=g.funding_epoch) THEN
    RAISE EXCEPTION 'drained unused grant requires original exact return receipt' USING ERRCODE='23514';
   END IF;
  END IF;
 END IF;
 RETURN NEW;
END $$;
COMMIT;
