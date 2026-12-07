-- Review artifact only. Do not run from gateway startup, MigrateDB, or a
-- production database. This migration intentionally cannot create a funded
-- grant or a lane-owned receipt. No owner IDs or balances are rewritten.
BEGIN;
SET LOCAL lock_timeout = '1s';
SET LOCAL statement_timeout = '5s';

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
    -- Epoch seconds from the DB clock. Expiry only removes dispatch authority.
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
    ),
    -- Remove this only in a separately reviewed activation migration, after all
    -- ordinary readers/writers, recovery workers, and compatibility gates exist.
    CONSTRAINT billing_lane_grants_v1_sealed CHECK (false)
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
            AND lane_quote_v1 @> '{"version":1}'::jsonb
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
    ) NOT VALID,
    ADD CONSTRAINT billing_finalizations_lane_v1_sealed CHECK (source <> 'lane_paid_v1') NOT VALID;

-- Separate lane states do not match any original settlement/refund work queue.
-- An existing ordinary owner cannot be converted to a lane owner; only a fresh
-- INSERT of the globally unique request ID can ever acquire lane ownership.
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
COMMIT;
