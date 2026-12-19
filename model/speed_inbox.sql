-- Additive PostgreSQL migration. The receipt, not this work queue, owns deduplication.
CREATE TABLE IF NOT EXISTS speed_billing_inbox (
    event_id varchar(128) PRIMARY KEY,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    user_id bigint NOT NULL CHECK (user_id > 0),
    digest char(64) NOT NULL,
    payload text NOT NULL,
    state varchar(12) NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','processing','done','review')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    lease varchar(64) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    due timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_speed_inbox_ready ON speed_billing_inbox (due, seq)
    WHERE state IN ('pending','processing');
CREATE INDEX IF NOT EXISTS idx_speed_inbox_user ON speed_billing_inbox (user_id, seq)
    WHERE state IN ('pending','processing');
CREATE INDEX IF NOT EXISTS idx_speed_inbox_done ON speed_billing_inbox (due)
    WHERE state = 'done';
