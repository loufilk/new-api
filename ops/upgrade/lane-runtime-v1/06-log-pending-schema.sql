-- Display reconciliation is a separate durable queue. A queue row never
-- authorizes a debit, refund, dispatch or a new owner. Completed rows are
-- removed; exhausted/conflicting rows remain visible with next_retry_at=0.
CREATE TABLE public.billing_lane_log_pending_v1 (
    request_id varchar(64) PRIMARY KEY
        REFERENCES public.billing_finalizations(request_id) ON DELETE RESTRICT,
    next_retry_at bigint NOT NULL CHECK (next_retry_at >= 0),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 32),
    last_error_code varchar(64) NOT NULL DEFAULT '',
    created_at bigint NOT NULL CHECK (created_at > 0),
    updated_at bigint NOT NULL CHECK (updated_at > 0),
    CHECK (request_id ~ '^[A-Za-z0-9_-]{1,64}$'),
    CHECK (attempts < 32 OR next_retry_at = 0)
);
CREATE INDEX billing_lane_log_pending_due_v1
    ON public.billing_lane_log_pending_v1 (next_retry_at, request_id)
    WHERE next_retry_at > 0;
