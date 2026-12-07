-- Operator policy action under the maintenance owner. Caller supplies the
-- exact already-reviewed ordinary account policy and user identity.
\set ON_ERROR_STOP on
\pset pager off
BEGIN ISOLATION LEVEL READ COMMITTED READ WRITE;
SET LOCAL search_path=pg_catalog,public;
SET LOCAL lock_timeout='3s';
SET LOCAL statement_timeout='15s';
SELECT id FROM public.users WHERE id=:'lane_user_id'::bigint FOR UPDATE;
SELECT EXISTS(SELECT 1 FROM public.users WHERE id=:'lane_user_id'::bigint AND deleted_at IS NULL
 AND quota=quota_paid AND quota_paid>=0 AND quota_bonus=0 AND quota_reward=0)
 AND EXISTS(SELECT 1 FROM public.billing_account_admission_policies WHERE user_id=:'lane_user_id'::bigint
 AND enabled AND revision=:'lane_policy_revision'::bigint AND max_pending=:'lane_max_pending'::integer
 AND max_reserved_quota=:'lane_max_reserved_quota'::bigint)
 AND NOT EXISTS(SELECT 1 FROM public.billing_finalizations WHERE user_id=:'lane_user_id'::bigint
 AND source<>'lane_paid_v1' AND state NOT IN('settled','refunded')) AS lane_enrollment_ok
\gset
\if :lane_enrollment_ok
\else
\echo Refused: account identity, paid-only wallet, policy revision, or ordinary outstanding owners.
SELECT 1/0;
\endif
INSERT INTO newapi_funded_lane_control_v1.accounts(user_id,enabled,policy_revision,max_pending,max_reserved_quota)
 VALUES(:'lane_user_id'::bigint,true,:'lane_policy_revision'::bigint,:'lane_max_pending'::integer,:'lane_max_reserved_quota'::bigint)
 ON CONFLICT(user_id) DO NOTHING;
SELECT EXISTS(SELECT 1 FROM newapi_funded_lane_control_v1.accounts WHERE user_id=:'lane_user_id'::bigint
 AND enabled AND policy_revision=:'lane_policy_revision'::bigint AND max_pending=:'lane_max_pending'::integer
 AND max_reserved_quota=:'lane_max_reserved_quota'::bigint) AS lane_enrollment_exact
\gset
\if :lane_enrollment_exact
\else
\echo Refused: existing enrollment has a different immutable policy snapshot.
SELECT 1/0;
\endif
COMMIT;
