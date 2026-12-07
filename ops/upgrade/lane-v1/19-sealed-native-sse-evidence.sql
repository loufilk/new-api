-- Sealed isolated companion after 09. It preserves the existing buffered
-- records and all owner/evidence immutability and atomicity checks. Neither
-- this schema change nor a proof_kind value authenticates arbitrary usage.
-- Only the private native HTTP custody constructs the SSE evidence in Go.
BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
ALTER TABLE public.billing_lane_usage_evidence_v1
 DROP CONSTRAINT IF EXISTS billing_lane_usage_evidence_v1_proof_kind_check;
ALTER TABLE public.billing_lane_usage_evidence_v1
 ADD CONSTRAINT billing_lane_usage_evidence_v1_proof_kind_check
 CHECK(proof_kind IN ('native_openai_chat_buffered_v1','native_openai_chat_sse_v1'));
COMMIT;
