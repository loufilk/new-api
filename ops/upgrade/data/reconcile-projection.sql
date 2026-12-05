\set ON_ERROR_STOP on
-- Only already emitted events; old writers and uncovered paths remain gaps.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '30s';
SET LOCAL lock_timeout = '1s';
SELECT count(*) AS event_owner_mismatches
FROM billing_projection_events e
LEFT JOIN billing_finalizations f USING (request_id)
WHERE f.request_id IS NULL OR f.state <> 'settled' OR f.user_id <> e.user_id
   OR f.token_id <> e.token_id OR f.source <> e.source OR f.actual_quota <> e.actual_quota;
SELECT count(*) AS applied_guard_mismatches
FROM billing_projection_applied a
LEFT JOIN billing_projection_events e USING (request_id)
WHERE e.request_id IS NULL OR a.payload_hash <> e.payload_hash;
SELECT count(*) AS delivered_without_guard
FROM billing_projection_events e
LEFT JOIN billing_projection_applied a USING (request_id)
WHERE e.delivered_at > 0 AND a.request_id IS NULL;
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
