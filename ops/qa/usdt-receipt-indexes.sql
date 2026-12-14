-- psql -X -h 127.0.0.1 -p <port> -d usdt_receipt_qa -f ops/qa/usdt-receipt-indexes.sql
-- Disposable PostgreSQL 18.6 only. Use a fresh database; discard it afterwards.
\set ON_ERROR_STOP on
DO $$ BEGIN
    IF current_database() <> 'usdt_receipt_qa' OR current_setting('server_version_num') <> '180006'
       OR inet_server_addr() IS DISTINCT FROM '127.0.0.1'::inet THEN
        RAISE EXCEPTION 'Requires isolated loopback usdt_receipt_qa on PG 18.6';
    END IF;
END $$;
\set usdt_db usdt_receipt_qa
\set usdt_schema receipt_fixture
CREATE SCHEMA receipt_fixture;
SET search_path = receipt_fixture, pg_catalog;
CREATE TABLE usdt_top_up_orders (
    id varchar(32) PRIMARY KEY, user_id bigint NOT NULL, created_at bigint NOT NULL,
    status varchar(16) NOT NULL, expires_at bigint NOT NULL
);
CREATE INDEX idx_usdt_user_created ON usdt_top_up_orders (user_id, created_at DESC);
INSERT INTO usdt_top_up_orders
SELECT lpad(n::text, 8, '0'), n % 137, n / 8,
       CASE WHEN n % 1000 = 0 THEN 'review' ELSE 'paid' END, 0
FROM generate_series(1, 100000) n;
INSERT INTO usdt_top_up_orders VALUES
    ('stale', 1, 12479, 'creating', 0), ('grace', 1, 12480, 'creating', 0),
    ('late', 1, 12478, 'confirming', 12499), ('exact', 1, 12477, 'confirming', 12500),
    ('unset', 1, 12476, 'confirming', 0);
ANALYZE usdt_top_up_orders;

-- Same ordering, status branches and strict boundaries as ReadUSDTReceipts.
CREATE TEMP VIEW recent AS SELECT * FROM usdt_top_up_orders ORDER BY created_at DESC, id DESC LIMIT 50;
CREATE TEMP VIEW review AS SELECT * FROM usdt_top_up_orders
    WHERE status = 'review' OR (status = 'creating' AND created_at < 12480)
       OR (status = 'confirming' AND expires_at > 0 AND expires_at < 12500)
    ORDER BY created_at DESC, id DESC LIMIT 50;
CREATE TEMP TABLE baseline AS SELECT ARRAY(SELECT id FROM recent) AS all_ids, ARRAY(SELECT id FROM review) AS review_ids;
EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM recent;
EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM review;
\set usdt_install on
\ir ../upgrade/usdt-receipt-indexes.sql
\ir ../upgrade/usdt-receipt-indexes.sql
\set usdt_install off
\ir ../upgrade/usdt-receipt-indexes.sql
EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM recent;
EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM review;

DO $$
DECLARE a varchar[]; r varchar[]; plan json;
BEGIN
    SELECT ARRAY(SELECT id FROM recent), ARRAY(SELECT id FROM review) INTO a, r;
    IF cardinality(a) <> 50 OR cardinality(r) <> 50 OR NOT EXISTS (
        SELECT FROM baseline WHERE all_ids = a AND review_ids = r
    ) OR NOT (r @> ARRAY['stale','late']::varchar[]) OR r && ARRAY['grace','exact','unset']::varchar[] THEN
        RAISE EXCEPTION 'Receipt order, limit or review eligibility changed';
    END IF;
    EXECUTE 'EXPLAIN (FORMAT JSON) SELECT * FROM recent' INTO plan;
    IF plan::text NOT LIKE '%idx_usdt_receipt_created_id%' THEN RAISE EXCEPTION 'Missing recent plan: %', plan; END IF;
    EXECUTE 'EXPLAIN (FORMAT JSON) SELECT * FROM review' INTO plan;
    IF plan::text NOT LIKE '%idx_usdt_review_created_id%' THEN RAISE EXCEPTION 'Missing review plan: %', plan; END IF;
END $$;
