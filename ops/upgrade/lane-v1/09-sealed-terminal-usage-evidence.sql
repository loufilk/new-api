-- Review-only after 01..08. No production caller, migration or unseal. Digest
-- shape and immutable links are not a substitute for future transport proof
-- or application validation of the exact canonical frozen quote/pricing.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
CREATE TABLE public.billing_lane_usage_evidence_v1 (
 request_id varchar(64) PRIMARY KEY REFERENCES public.billing_finalizations(request_id),
 proof_kind text NOT NULL CHECK(proof_kind='native_openai_chat_buffered_v1'),
 quote_digest varchar(64) NOT NULL CHECK(quote_digest ~ '^[a-f0-9]{64}$' AND quote_digest<>repeat('0',64)),
 outbound_digest varchar(64) NOT NULL CHECK(outbound_digest ~ '^[a-f0-9]{64}$' AND outbound_digest<>repeat('0',64)),
 terminal_response_digest varchar(64) NOT NULL CHECK(terminal_response_digest ~ '^[a-f0-9]{64}$' AND terminal_response_digest<>repeat('0',64)),
 prompt_tokens bigint NOT NULL CHECK(prompt_tokens BETWEEN 1 AND 2147483647),
 completion_tokens bigint NOT NULL CHECK(completion_tokens BETWEEN 0 AND 2147483647),
 total_tokens bigint NOT NULL CHECK(total_tokens BETWEEN 1 AND 2147483647 AND total_tokens=prompt_tokens+completion_tokens),
 reserved_quota bigint NOT NULL CHECK(reserved_quota BETWEEN 1 AND 2147483647),
 rounded_quota_decimal text NOT NULL CHECK(length(rounded_quota_decimal)<=1000 AND rounded_quota_decimal ~ '^[1-9][0-9]*$'),
 review_reason text NOT NULL CHECK(review_reason IN ('','quota_domain_overflow','reserved_quota_exceeded','output_limit_exceeded')),
 CONSTRAINT billing_lane_usage_evidence_v1_sealed CHECK(false)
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

-- Both directions defer to transaction end: a persisted observed/review owner
-- requires its unique immutable evidence, and orphan evidence cannot commit.
-- The evidence/readback pair uses PK lookups, never a history aggregate scan.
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
COMMIT;
