-- Isolated companion after 17 and 18. No runtime migration or seal removal.
-- The immutable plan fixes both monetary operation IDs before stop/close.
-- Absolute lease is chosen only in the eventual funding transaction and
-- retained with its original transfer; replay never moves that deadline.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE IF NOT EXISTS public.billing_lane_rotation_intents_v1 (
 rotation_id varchar(64) PRIMARY KEY CHECK(rotation_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 lane_id text NOT NULL, funding_epoch bigint NOT NULL CHECK(funding_epoch BETWEEN 1 AND 9223372036854775806),
 holder_generation bigint NOT NULL CHECK(holder_generation BETWEEN 1 AND 9223372036854775806),
 user_id bigint NOT NULL, token_id bigint NOT NULL, token_fingerprint varchar(64) NOT NULL,
 token_revision bigint NOT NULL, user_auth_version bigint NOT NULL, user_revision bigint NOT NULL,
 original_funding_transfer_id varchar(64) NOT NULL,
 return_id varchar(64) NOT NULL UNIQUE CHECK(return_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 next_transfer_id varchar(64) NOT NULL UNIQUE CHECK(next_transfer_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 next_amount bigint NOT NULL CHECK(next_amount BETWEEN 1 AND 2147483647),
 lease_seconds bigint NOT NULL CHECK(lease_seconds BETWEEN 1 AND 86400),
 signature varchar(64) NOT NULL CHECK(signature ~ '^[a-f0-9]{64}$'),
 UNIQUE(lane_id,funding_epoch),
 FOREIGN KEY(original_funding_transfer_id,lane_id,funding_epoch)
  REFERENCES public.billing_lane_transfers_v1(transfer_id,lane_id,funding_epoch),
 FOREIGN KEY(lane_id,funding_epoch,holder_generation,user_id,token_id,token_fingerprint,
             token_revision,user_auth_version,user_revision)
  REFERENCES public.billing_lane_grants_v1(lane_id,funding_epoch,holder_generation,user_id,token_id,
              token_fingerprint,token_revision,user_auth_version,user_revision),
 CONSTRAINT billing_lane_rotation_intents_v1_sealed CHECK(false)
);
DROP TRIGGER IF EXISTS billing_lane_rotation_intents_v1_immutable ON public.billing_lane_rotation_intents_v1;
CREATE TRIGGER billing_lane_rotation_intents_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_rotation_intents_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();

CREATE TABLE IF NOT EXISTS public.billing_lane_rotation_fundings_v1 (
 rotation_id varchar(64) PRIMARY KEY REFERENCES public.billing_lane_rotation_intents_v1(rotation_id),
 next_transfer_id varchar(64) NOT NULL UNIQUE,
 lane_id text NOT NULL, funding_epoch bigint NOT NULL,
 initial_lease_expires_at bigint NOT NULL CHECK(initial_lease_expires_at>0),
 FOREIGN KEY(next_transfer_id,lane_id,funding_epoch)
  REFERENCES public.billing_lane_transfers_v1(transfer_id,lane_id,funding_epoch),
 CONSTRAINT billing_lane_rotation_fundings_v1_sealed CHECK(false)
);
DROP TRIGGER IF EXISTS billing_lane_rotation_fundings_v1_immutable ON public.billing_lane_rotation_fundings_v1;
CREATE TRIGGER billing_lane_rotation_fundings_v1_immutable BEFORE UPDATE OR DELETE ON public.billing_lane_rotation_fundings_v1
 FOR EACH ROW EXECUTE FUNCTION public.guard_billing_lane_transfer_v1();

CREATE OR REPLACE FUNCTION public.check_lane_rotation_funding_v1() RETURNS trigger LANGUAGE plpgsql
SET search_path TO pg_catalog AS $$
DECLARE p public.billing_lane_rotation_intents_v1%ROWTYPE; f public.billing_lane_transfers_v1%ROWTYPE;
BEGIN
 SELECT * INTO STRICT p FROM public.billing_lane_rotation_intents_v1 WHERE rotation_id=NEW.rotation_id;
 SELECT * INTO STRICT f FROM public.billing_lane_transfers_v1 WHERE transfer_id=NEW.next_transfer_id;
 IF NEW.next_transfer_id<>p.next_transfer_id OR NEW.lane_id<>p.lane_id OR NEW.funding_epoch<>p.funding_epoch+1
    OR NEW.initial_lease_expires_at<>f.initial_lease_expires_at OR f.amount<>p.next_amount
    OR ROW(f.lane_id,f.funding_epoch,f.holder_generation,f.user_id,f.token_id,f.token_fingerprint,
           f.token_revision,f.user_auth_version,f.user_revision)
       IS DISTINCT FROM ROW(p.lane_id,p.funding_epoch+1,p.holder_generation+1,p.user_id,p.token_id,p.token_fingerprint,
                            p.token_revision,p.user_auth_version,p.user_revision) THEN
  RAISE EXCEPTION 'rotation funding must retain its exact original intent and transfer' USING ERRCODE='23514';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM public.billing_lane_used_returns_v1 r WHERE r.return_id=p.return_id
    AND r.lane_id=p.lane_id AND r.funding_epoch=p.funding_epoch AND r.funding_transfer_id=p.original_funding_transfer_id)
    AND NOT EXISTS(SELECT 1 FROM public.billing_lane_returns_v1 r WHERE r.return_id=p.return_id
    AND r.lane_id=p.lane_id AND r.funding_epoch=p.funding_epoch AND r.funding_transfer_id=p.original_funding_transfer_id) THEN
  RAISE EXCEPTION 'rotation requires the original committed closure receipt' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS billing_lane_rotation_funding_v1_exact ON public.billing_lane_rotation_fundings_v1;
CREATE CONSTRAINT TRIGGER billing_lane_rotation_funding_v1_exact AFTER INSERT ON public.billing_lane_rotation_fundings_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.check_lane_rotation_funding_v1();
COMMIT;
