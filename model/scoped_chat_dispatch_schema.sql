-- SOURCE-ONLY isolated fixture schema. NOT an automatic migration or a
-- production activation script. Apply only to a fresh, owned, disposable PG
-- database after its separate role/durability/loopback preflight succeeds.
-- Deliberately no IF NOT EXISTS: an unexpected old table is a hard refusal.
-- Preserve the original billing_finalizations owner; no second wallet/counter.
CREATE TABLE public.scoped_chat_dispatches_v1 (
    request_id varchar(64) PRIMARY KEY REFERENCES public.billing_finalizations(request_id) ON DELETE RESTRICT,
    attempt_id varchar(64) NOT NULL UNIQUE CHECK (attempt_id ~ '^[0-9a-f]{64}$'),
    owner_digest varchar(64) NOT NULL CHECK (owner_digest ~ '^[0-9a-f]{64}$'),
    token_revision bigint NOT NULL CHECK (token_revision > 0),
    user_revision bigint NOT NULL CHECK (user_revision > 0),
    user_auth_version bigint NOT NULL CHECK (user_auth_version > 0),
    quote_json text NOT NULL CHECK (octet_length(quote_json) BETWEEN 1 AND 8192),
    quote_digest varchar(64) NOT NULL CHECK (quote_digest ~ '^[0-9a-f]{64}$'),
    outbound_digest varchar(64) NOT NULL CHECK (outbound_digest ~ '^[0-9a-f]{64}$'),
    target_digest varchar(64) NOT NULL CHECK (target_digest ~ '^[0-9a-f]{64}$'),
    recovery_json text NOT NULL CHECK (octet_length(recovery_json) BETWEEN 1 AND 1024),
    state text NOT NULL CHECK (state IN ('claimed', 'observed')),
    response_digest varchar(64) NOT NULL DEFAULT '',
    prompt_tokens bigint NOT NULL DEFAULT 0 CHECK (prompt_tokens BETWEEN 0 AND 2147483647),
    completion_tokens bigint NOT NULL DEFAULT 0 CHECK (completion_tokens BETWEEN 0 AND 2147483647),
    total_tokens bigint NOT NULL DEFAULT 0 CHECK (total_tokens BETWEEN 0 AND 2147483647),
    actual_quota bigint NOT NULL DEFAULT 0 CHECK (actual_quota BETWEEN 0 AND 2147483647),
    rounded_quota text NOT NULL DEFAULT '' CHECK (octet_length(rounded_quota) <= 1024),
    review_reason text NOT NULL DEFAULT '' CHECK (review_reason IN ('', 'quota_domain_overflow', 'reserved_quota_exceeded', 'output_limit_exceeded', 'settlement_authority_unqualified')),
    CHECK (
        (state = 'claimed' AND response_digest = '' AND prompt_tokens = 0 AND completion_tokens = 0 AND total_tokens = 0 AND actual_quota = 0 AND rounded_quota = '' AND review_reason = '')
        OR
        (state = 'observed' AND response_digest ~ '^[0-9a-f]{64}$' AND prompt_tokens > 0 AND total_tokens = prompt_tokens + completion_tokens AND rounded_quota ~ '^[0-9]+$' AND
            ((review_reason = 'quota_domain_overflow' AND actual_quota = 0) OR (review_reason <> 'quota_domain_overflow' AND actual_quota > 0)))
    )
);
-- No grant, role creation, startup registration, ordinary worker query, or
-- automatic cleanup. The trusted isolated fixture owner must separately
-- install least-privilege writer guards. Evidence is retained, not expired.
