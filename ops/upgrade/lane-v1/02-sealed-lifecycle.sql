-- Review-only companion of 01-sealed-schema.sql. Still no funding, runtime
-- migration or activation. No CHECK(false) or lane-source seal is removed.
BEGIN;
SET LOCAL lock_timeout = '1s';
SET LOCAL statement_timeout = '5s';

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
    -- Stopping revokes new dispatch only; it cannot refund known/unknown holds.
    IF OLD.phase = 'open' AND NEW.phase = 'stopped' AND
       ROW(OLD.paid_available, OLD.key_available, OLD.held, OLD.spent,
           OLD.paid_returned, OLD.key_returned, OLD.open_requests)
       IS DISTINCT FROM
       ROW(NEW.paid_available, NEW.key_available, NEW.held, NEW.spent,
           NEW.paid_returned, NEW.key_returned, NEW.open_requests) THEN
        RAISE EXCEPTION 'lane stop cannot mutate financial counters' USING ERRCODE = '23514';
    END IF;
    -- A drain must prove the previous state was empty too. Zeroing counters in
    -- the same statement cannot manufacture a completed reconciliation.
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

-- This only constrains each existing owner's legal transition. It does NOT
-- replace atomic owner+grant accounting, a frozen-quote oracle, or an outbox.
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
COMMIT;
