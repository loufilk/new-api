-- UNRUN source fixture. A dedicated empty isolated PG18.6 schema must already
-- have 01 and 02 applied. Invoke with ON_ERROR_STOP and an explicit connection
-- setting lane_v1.fixture_mode=isolated. Never point this at production.
BEGIN;
DO $$ BEGIN
    IF coalesce(current_setting('lane_v1.fixture_mode', true), '') <> 'isolated' THEN
        RAISE EXCEPTION 'requires isolated fixture opt-in';
    END IF;
END $$;
-- This removes the seal ONLY on a session-local, transaction-rolled-back copy.
-- The real owner/grant tables remain sealed. No wallet/Key rows are touched.
CREATE TEMP TABLE lane_grant_fixture (LIKE public.billing_lane_grants_v1 INCLUDING ALL) ON COMMIT DROP;
ALTER TABLE pg_temp.lane_grant_fixture DROP CONSTRAINT billing_lane_grants_v1_sealed;
CREATE TRIGGER fixture_lifecycle BEFORE UPDATE OR DELETE ON pg_temp.lane_grant_fixture
    FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_grant_v1();
INSERT INTO pg_temp.lane_grant_fixture
(lane_id,funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
 token_revision,user_auth_version,user_revision,lease_expires_at,
 paid_budget,key_budget,paid_available,key_available,held,spent,paid_returned,key_returned,open_requests,phase)
VALUES ('isolated',1,1,1,1,repeat('a',64),1,1,1,
 floor(extract(epoch FROM clock_timestamp()))::bigint+3600,100,100,80,80,20,0,0,0,1,'open');

DO $$
DECLARE
    c text;
BEGIN
    -- Seal on the real table still denies an otherwise valid grant.
    BEGIN
        INSERT INTO public.billing_lane_grants_v1 SELECT * FROM pg_temp.lane_grant_fixture;
        RAISE EXCEPTION 'grant seal unexpectedly allowed insert';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS c = CONSTRAINT_NAME;
        IF c <> 'billing_lane_grants_v1_sealed' THEN RAISE; END IF;
    END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET token_revision=2;
        RAISE EXCEPTION 'Key authorization rebound';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET holder_generation=2;
        RAISE EXCEPTION 'holder generation rebound';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET user_auth_version=2;
        RAISE EXCEPTION 'user authorization rebound';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET user_revision=2;
        RAISE EXCEPTION 'user scope rebound';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET paid_budget=101,paid_available=81;
        RAISE EXCEPTION 'budget topped up in place';
    EXCEPTION WHEN check_violation THEN NULL; END;
    UPDATE pg_temp.lane_grant_fixture SET lease_expires_at=lease_expires_at+60;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET lease_expires_at=lease_expires_at-1;
        RAISE EXCEPTION 'deadline shortened';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET phase='stopped',held=0,open_requests=0,paid_available=100,key_available=100;
        RAISE EXCEPTION 'stop refunded possibly dispatched hold';
    EXCEPTION WHEN check_violation THEN NULL; END;
    UPDATE pg_temp.lane_grant_fixture SET phase='stopped';
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET phase='open';
        RAISE EXCEPTION 'stopped generation reopened';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET lease_expires_at=lease_expires_at+60;
        RAISE EXCEPTION 'stopped generation renewed';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET phase='drained',held=0,open_requests=0,paid_available=0,key_available=0,paid_returned=100,key_returned=100;
        RAISE EXCEPTION 'drain erased unresolved exposure';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        DELETE FROM pg_temp.lane_grant_fixture;
        RAISE EXCEPTION 'immutable grant deleted';
    EXCEPTION WHEN check_violation THEN NULL; END;
    IF NOT EXISTS (SELECT FROM pg_temp.lane_grant_fixture WHERE held=20 AND open_requests=1 AND paid_available=80 AND phase='stopped') THEN
        RAISE EXCEPTION 'failed operations changed original exposure';
    END IF;
END $$;
-- Expired generation is a separate original insert. No clock sleeps needed.
INSERT INTO pg_temp.lane_grant_fixture
SELECT 'expired',funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
 token_revision,user_auth_version,user_revision,1,
 paid_budget,key_budget,paid_available,key_available,held,spent,paid_returned,key_returned,open_requests,'open'
FROM pg_temp.lane_grant_fixture WHERE lane_id='isolated';
DO $$ BEGIN
    BEGIN
        UPDATE pg_temp.lane_grant_fixture SET lease_expires_at=9223372036854775807 WHERE lane_id='expired';
        RAISE EXCEPTION 'expired grant resurrected';
    EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
-- A minimal temporary owner shape tests only the state trigger. The real
-- owner shape, immutable binding and common-PK concurrency need their separate
-- PG integration fixture; no full receipt acceptance is claimed by this one.
CREATE TEMP TABLE lane_owner_transition_fixture(state text, actual_quota bigint) ON COMMIT DROP;
CREATE TRIGGER fixture_owner_transition BEFORE UPDATE ON pg_temp.lane_owner_transition_fixture
    FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_owner_transition_v1();
INSERT INTO pg_temp.lane_owner_transition_fixture VALUES ('lane_held_v1',0);
UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_dispatched_v1';
UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_unknown_v1';
DO $$ BEGIN
    BEGIN
        UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_refunded_v1';
        RAISE EXCEPTION 'unknown delivery refunded';
    EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_observed_v1',actual_quota=14;
DO $$ BEGIN
    BEGIN
        UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_settled_v1',actual_quota=13;
        RAISE EXCEPTION 'settled at different actual';
    EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_settled_v1';
DO $$ BEGIN
    BEGIN
        UPDATE pg_temp.lane_owner_transition_fixture SET state='lane_held_v1',actual_quota=0;
        RAISE EXCEPTION 'terminal owner reopened';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        UPDATE pg_temp.lane_owner_transition_fixture SET actual_quota=15;
        RAISE EXCEPTION 'terminal replay changed amount';
    EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
ROLLBACK;
