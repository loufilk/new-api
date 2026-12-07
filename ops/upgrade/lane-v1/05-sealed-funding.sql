-- Sealed prototype only, no runtime migration. Must follow 01 and 02 on a fresh
-- isolated review schema. This file does NOT remove any seal or grant a role.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_controls_v1 (
 lane_id text PRIMARY KEY CHECK (lane_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 user_id bigint NOT NULL CHECK(user_id>0), token_id bigint NOT NULL CHECK(token_id>0),
 token_fingerprint varchar(64) NOT NULL CHECK(token_fingerprint ~ '^[a-f0-9]{64}$'),
 last_epoch bigint NOT NULL CHECK(last_epoch>=0),
 last_generation bigint NOT NULL CHECK(last_generation>=0),
 UNIQUE(lane_id,user_id,token_id,token_fingerprint),
 CONSTRAINT billing_lane_controls_v1_sealed CHECK(false)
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
              token_fingerprint,token_revision,user_auth_version,user_revision),
 CONSTRAINT billing_lane_transfers_v1_sealed CHECK(false)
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
COMMIT;
