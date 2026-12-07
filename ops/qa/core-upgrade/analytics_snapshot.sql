BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='45s';
\o pg-events.jsonl
SELECT row_to_json(t) FROM (SELECT * FROM public.billing_projection_events ORDER BY request_id)t;
\o pg-applied.jsonl
SELECT row_to_json(t) FROM (SELECT * FROM public.billing_projection_applied ORDER BY request_id)t;
\o pg-buckets.jsonl
SELECT row_to_json(t) FROM (SELECT * FROM public.billing_projection_buckets ORDER BY bucket_start,user_id,token_id,source)t;
\o pg-sinks.jsonl
SELECT row_to_json(t) FROM (SELECT * FROM public.billing_projection_sinks ORDER BY sink_id)t;
\o pg-deliveries.jsonl
SELECT row_to_json(t) FROM (SELECT * FROM public.billing_projection_deliveries ORDER BY sink_id,request_id)t;
\o pg-receipts.jsonl
SELECT row_to_json(t) FROM (SELECT request_id,user_id,token_id,source,state,actual_quota,pre_consumed,source_held,token_held,paid,bonus,reward,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM public.billing_finalizations ORDER BY request_id)t;
\o
COMMIT;
