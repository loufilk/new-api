\if :{?qa_accounting_mode}
\set qa_accounting_attest true
\else
\set qa_accounting_attest false
\set qa_accounting_mode strict
\endif
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='45s';
SELECT :'qa_accounting_mode' = 'speed_first' AS qa_speed,
       :'qa_accounting_mode' IN ('strict', 'speed_first') AS qa_mode_valid \gset
\if :qa_mode_valid
\else
SELECT 1 / 0; -- Invalid harness mode; ON_ERROR_STOP must reject the export.
\endif
\if :qa_accounting_attest
SELECT count(*) AS qa_legacy_count FROM public.billing_finalizations \gset
SELECT to_regclass('public.speed_billing_receipts') IS NOT NULL AS qa_has_speed \gset
\if :qa_has_speed
SELECT count(*) AS qa_speed_count FROM public.speed_billing_receipts \gset
\else
\set qa_speed_count 0
\endif
\endif
\o receipts.jsonl
SELECT row_to_json(t) FROM (SELECT request_id,user_id,token_id,source,state,actual_quota,pre_consumed,source_held,token_held,paid,bonus,reward,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM billing_finalizations ORDER BY request_id)t;
\if :qa_speed
\o speed-receipts.jsonl
SELECT row_to_json(t) FROM (SELECT event_id,request_id,user_id,token_id,channel_id,funding_source,quota,
    model_name,use_group,prompt_tokens,completion_tokens,cache_read_tokens,cache_creation_tokens,adjustment
    FROM public.speed_billing_receipts ORDER BY request_id,event_id)t;
\endif
\o ledger.jsonl
SELECT row_to_json(t) FROM (SELECT l.id AS ledger_id,l.operation_id,o.idempotency_key,l.request_id,l.user_id,l.account,l.delta,o.operation,l.reference_type,l.reference_id,l.reason FROM balance_ledger l LEFT JOIN balance_ledger_operations o ON l.operation_id=o.id WHERE l.user_id IN (5301,5302) OR nullif(l.request_id,'') IS NOT NULL ORDER BY l.id)t;
\o usage.jsonl
SELECT row_to_json(t) FROM (SELECT id AS log_id,request_id,upstream_request_id,user_id,token_id,channel_id,quota,prompt_tokens,completion_tokens,type,model_name,"group",other FROM logs WHERE user_id IN (5301,5302) OR (type IN (2,5) AND nullif(request_id,'') IS NOT NULL) ORDER BY id)t;
\o pricing-options-after.jsonl
SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t;
\o balances-after.csv
SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id;
\o tokens-after.jsonl
SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t;
\o unresolved-owners.jsonl
SELECT row_to_json(t) FROM (SELECT request_id,state,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM billing_finalizations WHERE state NOT IN ('settled','refunded','released') OR next_retry_at<>0 OR settlement_log_retry_at<>0 ORDER BY request_id)t;
\o pending-projection.jsonl
SELECT to_regclass('public.billing_projection_events') IS NOT NULL AS has_projection \gset
\if :has_projection
SELECT row_to_json(t) FROM (SELECT request_id,created_at FROM public.billing_projection_events WHERE delivered_at=0 ORDER BY request_id)t;
\endif
\o
COMMIT;
\if :qa_accounting_attest
\o accounting-export.jsonl
SELECT json_build_object('schema',1,'mode',:'qa_accounting_mode','legacy_count',:qa_legacy_count::bigint,'speed_count',:qa_speed_count::bigint);
\o
\endif
