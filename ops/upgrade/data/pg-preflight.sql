\set ON_ERROR_STOP on
-- Read-only, no row payloads, SQL text, keys, connection strings or customer IDs.
-- Run via a read-only role against the intended database; capture before/after.
BEGIN READ ONLY;
SET LOCAL statement_timeout = '10s';
SET LOCAL lock_timeout = '1s';
SELECT current_setting('server_version') AS postgres_version,
       current_setting('max_connections') AS max_connections,
       current_setting('autovacuum') AS autovacuum,
       current_setting('autovacuum_vacuum_threshold') AS vacuum_threshold,
       current_setting('autovacuum_vacuum_scale_factor') AS vacuum_scale_factor;
SELECT state, wait_event_type, wait_event, count(*) AS connections
FROM pg_stat_activity WHERE datname=current_database()
GROUP BY state, wait_event_type, wait_event ORDER BY connections DESC;
SELECT c.relname, s.n_live_tup, s.n_dead_tup, s.n_mod_since_analyze,
       s.last_autovacuum, s.last_autoanalyze, c.reloptions,
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total_size,
       current_setting('autovacuum_vacuum_threshold')::numeric +
         current_setting('autovacuum_vacuum_scale_factor')::numeric * s.n_live_tup
         AS global_default_dead_tuple_trigger_not_table_override
FROM pg_stat_user_tables s JOIN pg_class c ON c.oid=s.relid
WHERE s.relname IN ('billing_finalizations','logs','quota_data','tasks',
 'billing_projection_events','billing_projection_applied','billing_projection_buckets')
ORDER BY pg_total_relation_size(c.oid) DESC;
SELECT t.relname, i.indexrelname, i.idx_scan, i.idx_tup_read, i.idx_tup_fetch,
       pg_size_pretty(pg_relation_size(i.indexrelid)) AS index_size,
       pg_get_indexdef(i.indexrelid) AS index_definition
FROM pg_stat_user_indexes i JOIN pg_stat_user_tables t ON t.relid=i.relid
WHERE t.relname IN ('billing_finalizations','logs','quota_data','tasks')
ORDER BY t.relname,i.indexrelname;
SELECT mode, granted, count(*) AS locks
FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
GROUP BY mode,granted ORDER BY granted,mode;
COMMIT;
