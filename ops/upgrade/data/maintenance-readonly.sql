-- Read-only operator inspection; no settings changes, VACUUM, DDL or wallet reads.
SELECT current_setting('server_version') AS version,
 current_setting('autovacuum_vacuum_threshold') AS vacuum_threshold,
 current_setting('autovacuum_vacuum_scale_factor') AS vacuum_scale,
 current_setting('autovacuum_analyze_threshold') AS analyze_threshold,
 current_setting('autovacuum_analyze_scale_factor') AS analyze_scale;
SELECT s.relname, s.n_live_tup, s.n_dead_tup, s.n_mod_since_analyze,
 s.last_autovacuum, s.last_autoanalyze, c.reloptions,
 current_setting('autovacuum_vacuum_threshold')::numeric +
 current_setting('autovacuum_vacuum_scale_factor')::numeric*GREATEST(c.reltuples,0) AS default_vacuum_trigger_estimate
FROM pg_stat_user_tables s JOIN pg_class c ON c.oid=s.relid
WHERE s.relname IN ('billing_finalizations','billing_projection_events','billing_projection_deliveries');
-- Above estimate uses defaults only; nonempty reloptions override it. Counts are
-- estimates, not evidence of corruption or a causal explanation of settlement failure.
SELECT t.relname AS table_name,i.relname AS index_name,x.indisvalid,x.indisready,
 pg_size_pretty(pg_relation_size(i.oid)) AS size,pg_get_indexdef(i.oid) AS definition
FROM pg_index x JOIN pg_class t ON t.oid=x.indrelid JOIN pg_class i ON i.oid=x.indexrelid
WHERE t.relname IN ('billing_finalizations','billing_projection_events','billing_projection_deliveries');
SELECT sink_id,count(*) FILTER(WHERE delivered_at=0) AS claimed_unacked,
 count(*) FILTER(WHERE delivered_at>0) AS acknowledged,
 min(lease_until) FILTER(WHERE delivered_at=0) AS oldest_lease
FROM billing_projection_deliveries GROUP BY sink_id;
-- Unclaimed backlog must also include events with no delivery row; evaluate
-- EXPLAIN and full anti-join scan cost on an authorized copy before scheduling it.
