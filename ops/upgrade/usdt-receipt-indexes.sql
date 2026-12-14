-- PostgreSQL / psql; run outside IM21's transaction, in a separate session.
-- Verify only by default. See usdt-epusdt.md for the explicit install step.
\set ON_ERROR_STOP on
\if :{?usdt_install}
\else
\set usdt_install false
\endif
SET search_path = pg_catalog, pg_temp;
SET lock_timeout = '5s';
SET statement_timeout = '30min';

SELECT current_database() = :'usdt_db' AND EXISTS (
    SELECT FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = :'usdt_schema' AND c.relname = 'usdt_top_up_orders'
      AND c.relkind = 'r' AND c.relpersistence = 'p'
) AS usdt_target \gset
\if :usdt_target
\else
DO $$ BEGIN RAISE EXCEPTION 'Check primary database, schema and USDT table migration'; END $$;
\endif

\if :usdt_install
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usdt_receipt_created_id
    ON :"usdt_schema".usdt_top_up_orders (created_at DESC, id DESC);
-- Keep the clock out of the predicate. ReadUSDTReceipts still checks both
-- expiry boundaries before LIMIT; paid / failed history is not in this tree.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usdt_review_created_id
    ON :"usdt_schema".usdt_top_up_orders (created_at DESC, id DESC)
    WHERE status::text = ANY (ARRAY['review', 'creating', 'confirming']);
\endif

-- IF NOT EXISTS alone silently accepts a failed build or a different index.
WITH expected(name, suffix) AS (
    VALUES ('idx_usdt_receipt_created_id', ''),
           ('idx_usdt_review_created_id',
            $pred$ WHERE ((status)::text = ANY (ARRAY['review'::text, 'creating'::text, 'confirming'::text]))$pred$)
)
SELECT count(*) = 2 AS usdt_verified
FROM expected e
JOIN pg_index i ON i.indexrelid = to_regclass(format('%I.%I', :'usdt_schema', e.name))
WHERE i.indrelid = to_regclass(format('%I.usdt_top_up_orders', :'usdt_schema'))
  AND i.indisvalid AND i.indisready AND i.indislive
  AND pg_get_indexdef(i.indexrelid) = format(
    'CREATE INDEX %I ON %I.usdt_top_up_orders USING btree (created_at DESC, id DESC)%s',
    e.name, :'usdt_schema', e.suffix) \gset
\if :usdt_verified
\echo Verified USDT receipt indexes.
\else
DO $$ BEGIN RAISE EXCEPTION 'Missing, invalid or unexpected USDT receipt index; inspect pg_index and pg_get_indexdef before retry'; END $$;
\endif
