-- Manual, separate analytical database only. Never run automatically at gateway startup.
-- Replace the database name deliberately in the approved namespace; all identifiers
-- must match the exporter configuration. No wallet authority or key ID is stored.
CREATE DATABASE IF NOT EXISTS newapi_analytics;
CREATE TABLE IF NOT EXISTS newapi_analytics.billing_events
(
 namespace LowCardinality(String),
 request_id String,
 user_id UInt64,
 source LowCardinality(String),
 actual_quota Int64,
 settled_at Int64,
 version UInt32,
 payload_hash FixedString(64)
)
ENGINE = MergeTree()
ORDER BY (namespace, request_id);
-- Append-only raw rows preserve every replay and conflicting payload. Do not add
-- a TTL or replacing engine that can erase a conflict before reconciliation.
-- Operator-only views, not tenant authorization boundaries.
-- Compare the full payload as well as its claimed hash: stale/copied hashes must
-- not let a different row silently become an arbitrary canonical event.
CREATE VIEW IF NOT EXISTS newapi_analytics.billing_events_current AS
 SELECT e.namespace,e.request_id,any(e.user_id) AS user_id,any(e.source) AS source,
 any(e.actual_quota) AS actual_quota,any(e.settled_at) AS settled_at,
 any(e.version) AS version,any(e.payload_hash) AS payload_hash
 FROM newapi_analytics.billing_events AS e
 GROUP BY e.namespace,e.request_id
 HAVING throwIf(uniqExact(tuple(e.user_id,e.source,e.actual_quota,e.settled_at,e.version,e.payload_hash))>1,'conflicting projection payload')=0;
CREATE VIEW IF NOT EXISTS newapi_analytics.billing_event_conflicts AS
 SELECT namespace,request_id,uniqExact(tuple(user_id,source,actual_quota,settled_at,version,payload_hash)) AS variants
 FROM newapi_analytics.billing_events GROUP BY namespace,request_id HAVING variants>1;
CREATE VIEW IF NOT EXISTS newapi_analytics.billing_daily AS
 SELECT namespace,toDate(toDateTime(settled_at,'UTC')) AS day,user_id,source,
 count() AS request_count,sum(actual_quota) AS actual_quota
 FROM newapi_analytics.billing_events_current
 GROUP BY namespace,day,user_id,source;
-- Do not query raw sums as business totals: duplicate replays are intentional.
-- Conflict throws from the canonical view; never filter bad IDs and call the
-- partial remainder a complete report. Compare by request ID against PG as well.
