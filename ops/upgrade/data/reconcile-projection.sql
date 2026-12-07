\set ON_ERROR_STOP on
-- Only already emitted events; old writers and uncovered paths remain gaps.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '30s';
SET LOCAL lock_timeout = '1s';
SELECT count(*) AS event_owner_mismatches
FROM billing_projection_events e
LEFT JOIN billing_finalizations f USING (request_id)
WHERE f.request_id IS NULL
   OR CASE
        WHEN f.source IN ('wallet','subscription') THEN f.state IS DISTINCT FROM 'settled'
        WHEN f.source = 'lane_paid_v1' THEN f.state IS DISTINCT FROM 'lane_settled_v1'
        ELSE true
      END
   OR f.user_id IS DISTINCT FROM e.user_id OR f.token_id IS DISTINCT FROM e.token_id
   OR f.source IS DISTINCT FROM e.source OR f.actual_quota IS DISTINCT FROM e.actual_quota;
-- Guard + bucket + ACK commit together. A guard with a reset/pending cursor
-- needs explicit replay/reconciliation, even when the bucket totals match.
SELECT count(*) AS applied_guard_mismatches
FROM billing_projection_applied a
LEFT JOIN billing_projection_events e USING (request_id)
WHERE e.request_id IS NULL OR a.payload_hash IS DISTINCT FROM e.payload_hash
   OR e.delivered_at IS NULL OR e.delivered_at <= 0;
-- A negative cursor would be invisible to both pending and delivered counts.
SELECT count(*) AS invalid_delivery_or_missing_guard
FROM billing_projection_events e
LEFT JOIN billing_projection_applied a USING (request_id)
WHERE e.delivered_at IS NULL OR e.delivered_at < 0
   OR (e.delivered_at > 0 AND a.request_id IS NULL);
WITH expected AS (
 SELECT (e.settled_at / 900) * 900 AS bucket_start, e.user_id, e.token_id, e.source,
        count(*) AS request_count, sum(e.actual_quota) AS total_quota
 FROM billing_projection_events e JOIN billing_projection_applied a USING (request_id)
 GROUP BY (e.settled_at / 900) * 900, e.user_id, e.token_id, e.source
)
SELECT count(*) AS bucket_differences
FROM expected e FULL OUTER JOIN billing_projection_buckets b
USING (bucket_start, user_id, token_id, source)
WHERE e.request_count IS DISTINCT FROM b.request_count
   OR e.total_quota IS DISTINCT FROM b.total_quota;
COMMIT;
