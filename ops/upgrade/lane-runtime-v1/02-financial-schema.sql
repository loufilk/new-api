-- Fresh production financial schema, included only by 01-install.sql.
-- The separate lane-v1 sealed fixture files are preserved verbatim.
-- Their financial invariants are reused under the independent runtime roles,
-- account allocation and writer-epoch gates installed in this transaction.


-- Financial contract from 01-sealed-schema.sql; runtime authorization is installed below.
CREATE TABLE public.billing_lane_grants_v1 (
    lane_id text NOT NULL CHECK (lane_id ~ '^[A-Za-z0-9_-]{1,64}$'),
    funding_epoch bigint NOT NULL CHECK (funding_epoch > 0),
    holder_generation bigint NOT NULL CHECK (holder_generation > 0),
    user_id bigint NOT NULL CHECK (user_id > 0),
    token_id bigint NOT NULL CHECK (token_id > 0),
    token_fingerprint varchar(64) NOT NULL CHECK (token_fingerprint ~ '^[a-f0-9]{64}$'),
    token_revision bigint NOT NULL CHECK (token_revision > 0),
    user_auth_version bigint NOT NULL CHECK (user_auth_version > 0),
    user_revision bigint NOT NULL CHECK (user_revision > 0),
    lease_expires_at bigint NOT NULL CHECK (lease_expires_at > 0),
    paid_budget bigint NOT NULL CHECK (paid_budget BETWEEN 1 AND 2147483647),
    key_budget bigint NOT NULL CHECK (key_budget BETWEEN 1 AND 2147483647),
    paid_available bigint NOT NULL CHECK (paid_available BETWEEN 0 AND paid_budget),
    key_available bigint NOT NULL CHECK (key_available BETWEEN 0 AND key_budget),
    held bigint NOT NULL CHECK (held BETWEEN 0 AND least(paid_budget, key_budget)),
    spent bigint NOT NULL CHECK (spent BETWEEN 0 AND least(paid_budget, key_budget)),
    paid_returned bigint NOT NULL CHECK (paid_returned BETWEEN 0 AND paid_budget),
    key_returned bigint NOT NULL CHECK (key_returned BETWEEN 0 AND key_budget),
    open_requests bigint NOT NULL CHECK (open_requests BETWEEN 0 AND held AND (open_requests = 0) = (held = 0)),
    phase text NOT NULL CHECK (phase IN ('open', 'stopped', 'drained')),
    PRIMARY KEY (lane_id, funding_epoch),
    UNIQUE (lane_id, holder_generation),
    UNIQUE (lane_id, funding_epoch, holder_generation, user_id, token_id, token_fingerprint, token_revision, user_auth_version, user_revision),
    CONSTRAINT billing_lane_grants_v1_conservation CHECK (
        paid_available::numeric + held + spent + paid_returned = paid_budget
        AND key_available::numeric + held + spent + key_returned = key_budget
        AND ((phase IN ('open', 'stopped') AND paid_returned = 0 AND key_returned = 0)
          OR (phase = 'drained' AND paid_available = 0 AND key_available = 0 AND held = 0 AND open_requests = 0))
    )
);
CREATE UNIQUE INDEX billing_lane_grants_v1_one_live_epoch
    ON public.billing_lane_grants_v1 (lane_id) WHERE phase <> 'drained';

ALTER TABLE public.billing_finalizations
    ADD COLUMN lane_id_v1 text,
    ADD COLUMN lane_epoch_v1 bigint,
    ADD COLUMN lane_generation_v1 bigint,
    ADD COLUMN lane_quote_v1 jsonb,
    ADD COLUMN lane_token_revision_v1 bigint,
    ADD COLUMN lane_user_auth_version_v1 bigint,
    ADD COLUMN lane_user_revision_v1 bigint,
    ADD CONSTRAINT billing_finalizations_lane_v1_fk FOREIGN KEY
        (lane_id_v1, lane_epoch_v1, lane_generation_v1, user_id, token_id, token_fingerprint, lane_token_revision_v1, lane_user_auth_version_v1, lane_user_revision_v1)
        REFERENCES public.billing_lane_grants_v1
        (lane_id, funding_epoch, holder_generation, user_id, token_id, token_fingerprint, token_revision, user_auth_version, user_revision)
        NOT VALID,
    ADD CONSTRAINT billing_finalizations_lane_v1_shape CHECK (
        (
            source <> 'lane_paid_v1'
            AND lane_id_v1 IS NULL AND lane_epoch_v1 IS NULL
            AND lane_generation_v1 IS NULL AND lane_quote_v1 IS NULL
            AND lane_token_revision_v1 IS NULL AND lane_user_auth_version_v1 IS NULL AND lane_user_revision_v1 IS NULL
        )
        OR (
            source = 'lane_paid_v1'
            AND lane_id_v1 IS NOT NULL AND lane_epoch_v1 IS NOT NULL
            AND lane_generation_v1 IS NOT NULL AND lane_quote_v1 IS NOT NULL
            AND lane_token_revision_v1 IS NOT NULL AND lane_token_revision_v1 > 0
            AND lane_user_auth_version_v1 IS NOT NULL AND lane_user_auth_version_v1 > 0
            AND lane_user_revision_v1 IS NOT NULL AND lane_user_revision_v1 > 0
            AND jsonb_typeof(lane_quote_v1) = 'object'
            AND lane_quote_v1 @> '{"version":2}'::jsonb
            AND lane_quote_v1 ? 'group_config_version'
            AND jsonb_typeof(lane_quote_v1->'group_config_version') = 'number'
            AND (lane_quote_v1->>'group_config_version')::numeric BETWEEN 0 AND 9223372036854775807
            AND trunc((lane_quote_v1->>'group_config_version')::numeric) = (lane_quote_v1->>'group_config_version')::numeric
            AND (lane_quote_v1->>'input_limit')::numeric BETWEEN 1 AND 2147483647
            AND (lane_quote_v1->>'provider_contract_digest') ~ '^[a-f0-9]{64}$'
            AND octet_length(lane_quote_v1::text) <= 4096
            AND token_id > 0 AND token_fingerprint ~ '^[a-f0-9]{64}$'
            AND source_held BETWEEN 1 AND 2147483647
            AND source_held = token_held AND source_held = pre_consumed AND source_held = paid
            AND bonus = 0 AND reward = 0 AND subscription_id = 0 AND subscription_period = 0
            AND actual_quota BETWEEN 0 AND 2147483647
            AND ((state IN ('lane_held_v1', 'lane_dispatched_v1', 'lane_unknown_v1', 'lane_refunded_v1') AND actual_quota = 0)
              OR (state IN ('lane_observed_v1', 'lane_settled_v1') AND actual_quota <= source_held)
              OR state = 'lane_review_v1')
            AND settlement_recovery = '' AND next_retry_at = 0
            AND settlement_log_retry_at = 0 AND task_id = 0 AND task_public_id = ''
        )
    ) NOT VALID;

CREATE FUNCTION public.reject_billing_lane_owner_rebind_v1()
RETURNS trigger
LANGUAGE plpgsql
SET search_path TO pg_catalog
AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.source = 'lane_paid_v1' THEN
            RAISE EXCEPTION 'retained lane request ownership cannot be deleted';
        END IF;
        RETURN OLD;
    END IF;
    IF OLD.source = 'lane_paid_v1' OR NEW.source = 'lane_paid_v1' THEN
        IF ROW(OLD.source, OLD.request_id, OLD.user_id, OLD.token_id, OLD.token_fingerprint,
               OLD.source_held, OLD.token_held, OLD.pre_consumed, OLD.paid,
               OLD.bonus, OLD.reward, OLD.subscription_id, OLD.subscription_period,
               OLD.lane_id_v1, OLD.lane_epoch_v1, OLD.lane_generation_v1, OLD.lane_quote_v1,
               OLD.lane_token_revision_v1, OLD.lane_user_auth_version_v1, OLD.lane_user_revision_v1)
            IS DISTINCT FROM
           ROW(NEW.source, NEW.request_id, NEW.user_id, NEW.token_id, NEW.token_fingerprint,
               NEW.source_held, NEW.token_held, NEW.pre_consumed, NEW.paid,
               NEW.bonus, NEW.reward, NEW.subscription_id, NEW.subscription_period,
               NEW.lane_id_v1, NEW.lane_epoch_v1, NEW.lane_generation_v1, NEW.lane_quote_v1,
               NEW.lane_token_revision_v1, NEW.lane_user_auth_version_v1, NEW.lane_user_revision_v1)
        THEN
            RAISE EXCEPTION 'lane request ownership and quote are immutable';
        END IF;
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER billing_finalizations_lane_v1_no_rebind
    BEFORE UPDATE ON public.billing_finalizations
    FOR EACH ROW WHEN (OLD.source = 'lane_paid_v1' OR NEW.source = 'lane_paid_v1')
    EXECUTE FUNCTION public.reject_billing_lane_owner_rebind_v1();
CREATE TRIGGER billing_finalizations_lane_v1_no_delete
    BEFORE DELETE ON public.billing_finalizations
    FOR EACH ROW WHEN (OLD.source = 'lane_paid_v1')
    EXECUTE FUNCTION public.reject_billing_lane_owner_rebind_v1();


-- Financial contract from 02-sealed-lifecycle.sql; runtime authorization is installed below.
CREATE FUNCTION public.guard_billing_lane_grant_v1()
RETURNS trigger
LANGUAGE plpgsql
SET search_path TO pg_catalog
AS $$
DECLARE
    wall_now bigint;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'retained lane grant cannot be deleted' USING ERRCODE = '23514';
    END IF;
    IF ROW(OLD.lane_id, OLD.funding_epoch, OLD.holder_generation, OLD.user_id,
           OLD.token_id, OLD.token_fingerprint, OLD.token_revision,
           OLD.user_auth_version, OLD.user_revision, OLD.paid_budget, OLD.key_budget)
       IS DISTINCT FROM
       ROW(NEW.lane_id, NEW.funding_epoch, NEW.holder_generation, NEW.user_id,
           NEW.token_id, NEW.token_fingerprint, NEW.token_revision,
           NEW.user_auth_version, NEW.user_revision, NEW.paid_budget, NEW.key_budget) THEN
        RAISE EXCEPTION 'lane grant identity and allocation are immutable' USING ERRCODE = '23514';
    END IF;
    IF (OLD.phase = 'stopped' AND NEW.phase = 'open') OR
       (OLD.phase = 'drained' AND NEW IS DISTINCT FROM OLD) OR
       (OLD.phase = 'open' AND NEW.phase = 'drained') THEN
        RAISE EXCEPTION 'lane phase cannot reopen or bypass stop' USING ERRCODE = '23514';
    END IF;
    IF NEW.spent < OLD.spent OR NEW.paid_returned < OLD.paid_returned OR
       NEW.key_returned < OLD.key_returned THEN
        RAISE EXCEPTION 'lane committed totals cannot decrease' USING ERRCODE = '23514';
    END IF;
    IF NEW.lease_expires_at IS DISTINCT FROM OLD.lease_expires_at THEN
        wall_now := floor(extract(epoch FROM clock_timestamp()))::bigint;
        IF OLD.phase <> 'open' OR NEW.phase <> 'open' OR
           OLD.lease_expires_at <= wall_now OR NEW.lease_expires_at <= OLD.lease_expires_at OR
           ROW(OLD.paid_available, OLD.key_available, OLD.held, OLD.spent,
               OLD.paid_returned, OLD.key_returned, OLD.open_requests)
           IS DISTINCT FROM
           ROW(NEW.paid_available, NEW.key_available, NEW.held, NEW.spent,
               NEW.paid_returned, NEW.key_returned, NEW.open_requests) THEN
            RAISE EXCEPTION 'lane lease renewal requires live unchanged allocation' USING ERRCODE = '23514';
        END IF;
    END IF;
    IF OLD.phase = 'open' AND NEW.phase = 'stopped' AND
       ROW(OLD.paid_available, OLD.key_available, OLD.held, OLD.spent,
           OLD.paid_returned, OLD.key_returned, OLD.open_requests)
       IS DISTINCT FROM
       ROW(NEW.paid_available, NEW.key_available, NEW.held, NEW.spent,
           NEW.paid_returned, NEW.key_returned, NEW.open_requests) THEN
        RAISE EXCEPTION 'lane stop cannot mutate financial counters' USING ERRCODE = '23514';
    END IF;
    IF OLD.phase = 'stopped' AND NEW.phase = 'drained' AND
       (OLD.held <> 0 OR OLD.open_requests <> 0 OR NEW.spent <> OLD.spent OR
        NEW.paid_returned <> OLD.paid_available OR NEW.key_returned <> OLD.key_available) THEN
        RAISE EXCEPTION 'lane drain requires resolved original exposure' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER billing_lane_grants_v1_lifecycle
    BEFORE UPDATE OR DELETE ON public.billing_lane_grants_v1
    FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_grant_v1();

CREATE FUNCTION public.guard_billing_lane_owner_transition_v1()
RETURNS trigger
LANGUAGE plpgsql
SET search_path TO pg_catalog
AS $$
BEGIN
    IF NEW.state = OLD.state THEN
        IF NEW.actual_quota IS DISTINCT FROM OLD.actual_quota THEN
            RAISE EXCEPTION 'lane observed amount cannot change on replay' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    IF NOT (
        (OLD.state = 'lane_held_v1' AND NEW.state IN ('lane_dispatched_v1','lane_refunded_v1')) OR
        (OLD.state = 'lane_dispatched_v1' AND NEW.state IN ('lane_unknown_v1','lane_observed_v1','lane_review_v1')) OR
        (OLD.state = 'lane_unknown_v1' AND NEW.state IN ('lane_observed_v1','lane_review_v1')) OR
        (OLD.state = 'lane_observed_v1' AND NEW.state = 'lane_settled_v1')
    ) THEN
        RAISE EXCEPTION 'invalid lane owner transition' USING ERRCODE = '23514';
    END IF;
    IF OLD.state = 'lane_observed_v1' AND NEW.actual_quota IS DISTINCT FROM OLD.actual_quota THEN
        RAISE EXCEPTION 'lane settlement must retain observed amount' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER billing_finalizations_lane_v1_transition
    BEFORE UPDATE ON public.billing_finalizations
    FOR EACH ROW WHEN (OLD.source = 'lane_paid_v1')
    EXECUTE FUNCTION public.guard_billing_lane_owner_transition_v1();


-- Financial contract from 05-sealed-funding.sql; runtime authorization is installed below.
CREATE TABLE public.billing_lane_controls_v1 (
 lane_id text PRIMARY KEY CHECK (lane_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 token_fingerprint varchar(64) NOT NULL CHECK(token_fingerprint ~ '^[a-f0-9]{64}$'),
 last_epoch bigint NOT NULL CHECK(last_epoch>=0),
 last_generation bigint NOT NULL CHECK(last_generation>=0),
 UNIQUE(lane_id,user_id,token_id,token_fingerprint)
);
CREATE TABLE public.billing_lane_transfers_v1 (
 transfer_id varchar(64) PRIMARY KEY CHECK(transfer_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL, holder_generation bigint NOT NULL,
 user_id bigint NOT NULL, token_id bigint NOT NULL, token_fingerprint varchar(64) NOT NULL,
 token_revision bigint NOT NULL, user_auth_version bigint NOT NULL, user_revision bigint NOT NULL,
 amount bigint NOT NULL CHECK(amount BETWEEN 1 AND 2147483647),
 initial_lease_expires_at bigint NOT NULL CHECK(initial_lease_expires_at>0),
 signature varchar(64) NOT NULL CHECK(signature ~ '^[a-f0-9]{64}$'),
 paid_before bigint NOT NULL CHECK(paid_before BETWEEN 0 AND 9007199254740991),
 paid_after bigint NOT NULL CHECK(paid_after BETWEEN 0 AND 9007199254740991),
 key_remaining_before bigint NOT NULL CHECK(key_remaining_before BETWEEN 0 AND 9007199254740991),
 key_remaining_after bigint NOT NULL CHECK(key_remaining_after BETWEEN 0 AND 9007199254740991),
 key_used bigint NOT NULL CHECK(key_used BETWEEN 0 AND 9007199254740991),
 ledger_operation_id bigint NOT NULL UNIQUE REFERENCES public.balance_ledger_operations(id),
 UNIQUE(lane_id,funding_epoch), UNIQUE(transfer_id,lane_id,funding_epoch),
 CHECK(paid_before-paid_after=amount AND key_remaining_before-key_remaining_after=amount),
 FOREIGN KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
             token_revision,user_auth_version,user_revision)
 REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch,holder_generation,user_id,token_id,
              token_fingerprint,token_revision,user_auth_version,user_revision)
);
ALTER TABLE public.billing_lane_grants_v1 ADD COLUMN funding_transfer_id varchar(64) NOT NULL,
 ADD CONSTRAINT billing_lane_grant_control_v1_fk FOREIGN KEY(lane_id,user_id,token_id,token_fingerprint)
 REFERENCES public.billing_lane_controls_v1(lane_id,user_id,token_id,token_fingerprint),
 ADD CONSTRAINT billing_lane_grant_transfer_v1_fk
 FOREIGN KEY(funding_transfer_id,lane_id,funding_epoch)
 REFERENCES public.billing_lane_transfers_v1(transfer_id,lane_id,funding_epoch)
 DEFERRABLE INITIALLY DEFERRED;
CREATE FUNCTION public.guard_billing_lane_funding_reference_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 IF NEW.funding_transfer_id IS DISTINCT FROM OLD.funding_transfer_id THEN
  RAISE EXCEPTION 'lane funding receipt cannot be rebound' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_funding_reference_v1_immutable BEFORE UPDATE ON public.billing_lane_grants_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_funding_reference_v1();
CREATE FUNCTION public.guard_billing_lane_transfer_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'lane funding transfer is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_transfer_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_transfers_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();
CREATE FUNCTION public.guard_billing_lane_control_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 IF TG_OP='DELETE' THEN
  RAISE EXCEPTION 'lane generation fence cannot be deleted' USING ERRCODE='23514';
 END IF;
 IF ROW(OLD.lane_id,OLD.user_id,OLD.token_id,OLD.token_fingerprint)
    IS DISTINCT FROM ROW(NEW.lane_id,NEW.user_id,NEW.token_id,NEW.token_fingerprint)
    OR NEW.last_epoch::numeric<>OLD.last_epoch::numeric+1
    OR NEW.last_generation::numeric<>OLD.last_generation::numeric+1 THEN
  RAISE EXCEPTION 'lane control may only advance the original generation' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_control_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_controls_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_control_v1();


-- Financial contract from 06-sealed-unused-return.sql; runtime authorization is installed below.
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
              token_fingerprint,token_revision,user_auth_version,user_revision)
);
CREATE TRIGGER billing_lane_return_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_returns_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();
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

CREATE INDEX billing_finalizations_lane_v1_epoch ON public.billing_finalizations(lane_id_v1,lane_epoch_v1)
 WHERE lane_id_v1 IS NOT NULL;


-- Financial contract from 08-sealed-fresh-owner-gate.sql; runtime authorization is installed below.
CREATE OR REPLACE FUNCTION public.guard_billing_lane_new_owner_v1() RETURNS trigger LANGUAGE plpgsql VOLATILE
SET search_path TO pg_catalog SET row_security TO off AS $$
DECLARE g public.billing_lane_grants_v1%ROWTYPE; owner_count bigint;
BEGIN
 IF NEW.state<>'lane_held_v1' OR NEW.actual_quota<>0 THEN
  RAISE EXCEPTION 'new lane owner must start held with zero actual usage' USING ERRCODE='23514';
 END IF;
 SELECT * INTO STRICT g FROM public.billing_lane_grants_v1
  WHERE lane_id=NEW.lane_id_v1 AND funding_epoch=NEW.lane_epoch_v1 FOR NO KEY UPDATE;
 IF g.phase<>'open' OR g.lease_expires_at<=floor(extract(epoch FROM clock_timestamp()))::bigint
    OR NEW.source_held<1 OR NEW.source_held>g.paid_available OR NEW.source_held>g.key_available THEN
  RAISE EXCEPTION 'fresh lane owner requires live original grant with available cap' USING ERRCODE='23514';
 END IF;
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


-- Financial contract from 09-sealed-terminal-usage-evidence.sql; runtime authorization is installed below.
CREATE TABLE public.billing_lane_usage_evidence_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_finalizations(request_id),
 proof_kind text NOT NULL CHECK(proof_kind IN ('native_openai_chat_buffered_v1','native_openai_chat_sse_v1')),
 quote_digest varchar(64) NOT NULL CHECK(quote_digest ~ '^[a-f0-9]{64}$' AND quote_digest<>repeat('0',64)),
 outbound_digest varchar(64) NOT NULL CHECK(outbound_digest ~ '^[a-f0-9]{64}$' AND outbound_digest<>repeat('0',64)),
 terminal_response_digest varchar(64) NOT NULL CHECK(terminal_response_digest ~ '^[a-f0-9]{64}$' AND terminal_response_digest<>repeat('0',64)),
 prompt_tokens bigint NOT NULL CHECK(prompt_tokens BETWEEN 1 AND 2147483647),
 completion_tokens bigint NOT NULL CHECK(completion_tokens BETWEEN 0 AND 2147483647),
 total_tokens bigint NOT NULL CHECK(total_tokens BETWEEN 1 AND 2147483647 AND total_tokens=prompt_tokens+completion_tokens),
 reserved_quota bigint NOT NULL CHECK(reserved_quota BETWEEN 1 AND 2147483647),
 rounded_quota_decimal text NOT NULL CHECK(length(rounded_quota_decimal)<=1000 AND rounded_quota_decimal ~ '^[1-9][0-9]*$'),
 review_reason text NOT NULL CHECK(review_reason IN ('','quota_domain_overflow','reserved_quota_exceeded','output_limit_exceeded','input_limit_exceeded'))
);
CREATE FUNCTION public.reject_lane_usage_evidence_rewrite_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'retained lane terminal usage evidence is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_usage_evidence_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_usage_evidence_v1
 FOR EACH ROW EXECUTE FUNCTION public.reject_lane_usage_evidence_rewrite_v1();

CREATE FUNCTION public.check_lane_usage_original_owner_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE;
BEGIN
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id FOR UPDATE;
 IF o.source<>'lane_paid_v1' OR o.state NOT IN ('lane_dispatched_v1','lane_unknown_v1') OR o.actual_quota<>0 OR o.source_held<>NEW.reserved_quota THEN
  RAISE EXCEPTION 'terminal lane evidence requires original sent owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER billing_lane_usage_original_owner_v1 BEFORE INSERT ON public.billing_lane_usage_evidence_v1
 FOR EACH ROW EXECUTE FUNCTION public.check_lane_usage_original_owner_v1();

CREATE FUNCTION public.check_lane_usage_owner_atomic_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE o public.billing_finalizations%ROWTYPE; e public.billing_lane_usage_evidence_v1%ROWTYPE;
        expected_outbound text; measured numeric; expected_reason text; expected_actual bigint;
BEGIN
 SELECT * INTO STRICT o FROM public.billing_finalizations WHERE request_id=NEW.request_id;
 SELECT * INTO STRICT e FROM public.billing_lane_usage_evidence_v1 WHERE request_id=NEW.request_id;
 SELECT string_agg(lpad(to_hex(b.val::integer),2,'0'),'' ORDER BY b.ord) INTO expected_outbound
  FROM jsonb_array_elements_text(o.lane_quote_v1->'outbound_digest') WITH ORDINALITY AS b(val,ord);
 IF o.source<>'lane_paid_v1' OR o.source_held<>e.reserved_quota OR expected_outbound IS DISTINCT FROM e.outbound_digest THEN
  RAISE EXCEPTION 'terminal lane evidence mismatches original owner or outbound' USING ERRCODE='23514';
 END IF;
 measured:=e.rounded_quota_decimal::numeric;
 expected_reason:=CASE WHEN measured>2147483647 THEN 'quota_domain_overflow'
  WHEN e.prompt_tokens>(o.lane_quote_v1->>'input_limit')::bigint THEN 'input_limit_exceeded'
  WHEN measured>o.source_held THEN 'reserved_quota_exceeded'
  WHEN e.completion_tokens>(o.lane_quote_v1->>'output_limit')::bigint THEN 'output_limit_exceeded' ELSE '' END;
 expected_actual:=CASE WHEN expected_reason='quota_domain_overflow' THEN 0 ELSE measured::bigint END;
 IF e.review_reason<>expected_reason OR o.actual_quota<>expected_actual OR
    (expected_reason='' AND o.state NOT IN ('lane_observed_v1','lane_settled_v1')) OR
    (expected_reason<>'' AND o.state<>'lane_review_v1') THEN
  RAISE EXCEPTION 'terminal lane evidence and held review or observed state disagree' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER billing_lane_usage_evidence_atomic_v1 AFTER INSERT ON public.billing_lane_usage_evidence_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.check_lane_usage_owner_atomic_v1();
CREATE CONSTRAINT TRIGGER billing_lane_usage_owner_atomic_v1 AFTER INSERT OR UPDATE ON public.billing_finalizations
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.source='lane_paid_v1' AND NEW.state IN ('lane_observed_v1','lane_review_v1','lane_settled_v1'))
 EXECUTE FUNCTION public.check_lane_usage_owner_atomic_v1();


-- Financial contract from 10-sealed-settlement-event.sql; runtime authorization is installed below.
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
 UNIQUE(lane_id,funding_epoch,spent_before),
 FOREIGN KEY(lane_id,funding_epoch) REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch)
);
CREATE FUNCTION public.reject_lane_settlement_event_rewrite_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$ BEGIN
 RAISE EXCEPTION 'retained lane settlement event is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER billing_lane_settlement_events_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_settlement_events_v1
 FOR EACH ROW EXECUTE FUNCTION public.reject_lane_settlement_event_rewrite_v1();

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


-- Financial contract from 12-sealed-never-dispatched-cancellation.sql; runtime authorization is installed below.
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
 prepared_xid xid8 NOT NULL UNIQUE DEFAULT pg_current_xact_id(),
 CHECK(paid_available_after=paid_available_before+reserved_quota
  AND key_available_after=key_available_before+reserved_quota
  AND held_after=held_before-reserved_quota AND open_after=open_before-1),
 FOREIGN KEY(lane_id,funding_epoch) REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch)
);
CREATE INDEX billing_lane_cancellation_events_v1_epoch
 ON public.billing_lane_cancellation_events_v1(lane_id,funding_epoch);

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


-- Financial contract from 14-sealed-projection.sql; runtime authorization is installed below.
CREATE TABLE public.billing_lane_projection_pending_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_lane_settlement_events_v1(request_id),
 enqueued_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX billing_lane_projection_pending_v1_order
 ON public.billing_lane_projection_pending_v1(enqueued_at,request_id);

CREATE TABLE public.billing_lane_projection_sweep_v1 (
 slot smallint PRIMARY KEY CHECK(slot=1),
 round_high_id varchar(64) NOT NULL DEFAULT '',
 after_request_id varchar(64) NOT NULL DEFAULT '',
 CHECK((round_high_id='' AND after_request_id='') OR
   (round_high_id ~ '^[A-Za-z0-9_-]{1,64}$' AND after_request_id ~ '^[A-Za-z0-9_-]{1,64}$'
    AND after_request_id<round_high_id))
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
 event_hash varchar(64) NOT NULL CHECK(event_hash ~ '^[a-f0-9]{64}$')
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
 PRIMARY KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,channel_id)
);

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


-- Financial contract from 17-sealed-used-return.sql; runtime authorization is installed below.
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
              token_fingerprint,token_revision,user_auth_version,user_revision)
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


-- Financial contract from 18-sealed-dispatch-control-fence.sql; runtime authorization is installed below.
CREATE OR REPLACE FUNCTION public.guard_billing_lane_dispatch_control_v1()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE c public.billing_lane_controls_v1%ROWTYPE;
BEGIN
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
