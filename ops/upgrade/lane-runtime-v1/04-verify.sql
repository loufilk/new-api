-- Read-only operational inventory. Run as the restricted runtime login with
-- the same manifest variables as the installer. No credential material exits.
\set ON_ERROR_STOP on
\pset pager off
BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path=pg_catalog,public;
SET LOCAL statement_timeout='30s';
SELECT system_identifier,database_oid,login_oid,generation
 FROM newapi_account_admission_control_v1.require_writer_epoch(:'lane_generation'::bigint,:'lane_candidate_sha256',:'lane_retired_login_ids');
SELECT newapi_funded_lane_control_v1.require_runtime(:'lane_generation'::bigint,:'lane_candidate_sha256') AS funded_runtime_authorized;
SELECT lane_id,funding_epoch,holder_generation,user_id,token_id,phase,lease_expires_at,max_pending,max_reserved_quota,
 paid_budget,key_budget,paid_available,key_available,held,spent,paid_returned,key_returned,open_requests,
 paid_available::numeric+held+spent+paid_returned=paid_budget AS paid_conserved,
 key_available::numeric+held+spent+key_returned=key_budget AS key_conserved
 FROM public.billing_lane_grants_v1 ORDER BY user_id,lane_id,funding_epoch;
SELECT a.user_id,a.enabled,a.policy_revision,a.max_pending,a.max_reserved_quota,
 coalesce(sum(g.max_pending) FILTER(WHERE g.phase<>'drained'),0) AS allocated_pending,
 coalesce(sum(g.max_reserved_quota) FILTER(WHERE g.phase<>'drained'),0) AS allocated_reserved,
 coalesce(sum(g.max_pending) FILTER(WHERE g.phase<>'drained'),0)<=a.max_pending AS pending_cap_conserved,
 coalesce(sum(g.max_reserved_quota) FILTER(WHERE g.phase<>'drained'),0)<=a.max_reserved_quota AS reserved_cap_conserved
 FROM newapi_funded_lane_control_v1.accounts a LEFT JOIN public.billing_lane_grants_v1 g ON g.user_id=a.user_id
 GROUP BY a.user_id ORDER BY a.user_id;
SELECT o.request_id,o.user_id,o.token_id,o.lane_id_v1,o.lane_epoch_v1,o.lane_generation_v1,o.state,o.source_held,o.actual_quota,
 u.proof_kind,u.review_reason,(e.request_id IS NOT NULL) AS has_settlement,(c.request_id IS NOT NULL) AS has_cancellation,
 (p.request_id IS NOT NULL) AS counters_applied,(x.request_id IS NOT NULL) AS analytical_event
 FROM public.billing_finalizations o
 LEFT JOIN public.billing_lane_usage_evidence_v1 u ON u.request_id=o.request_id
 LEFT JOIN public.billing_lane_settlement_events_v1 e ON e.request_id=o.request_id
 LEFT JOIN public.billing_lane_cancellation_events_v1 c ON c.request_id=o.request_id
 LEFT JOIN public.billing_lane_projection_applied_v1 p ON p.request_id=o.request_id
 LEFT JOIN public.billing_projection_events x ON x.request_id=o.request_id
 WHERE o.source='lane_paid_v1' ORDER BY o.request_id;
COMMIT;
