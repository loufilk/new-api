package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The PG fixture requires a dedicated, empty loopback PG18.6 database and role.
// The CH fixture creates and removes only its unique loopback test database.
func TestProjectionExportRealPGClickHouseOutageAndLostResponseReplay(t *testing.T) {
	endpoint := os.Getenv("TEST_PROJECTION_CLICKHOUSE_HTTP")
	if endpoint == "" {
		t.Skip("requires disposable literal-loopback ClickHouse and projection PG fixture")
	}
	u, err := url.Parse(endpoint)
	require.NoError(t, err)
	ip := net.ParseIP(u.Hostname())
	require.NotNil(t, ip)
	require.True(t, ip.IsLoopback())
	require.Contains(t, []string{"http", "https"}, u.Scheme)
	require.Nil(t, u.User)
	require.Empty(t, u.RawQuery)
	require.Empty(t, u.Fragment)
	require.Contains(t, []string{"", "/"}, u.Path)
	db := exportTestDB(t)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("fixture redirects forbidden") },
	}
	t.Cleanup(transport.CloseIdleConnections)
	query := func(sql string) (int, []byte) {
		t.Helper()
		queryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		target := *u
		q := target.Query()
		q.Set("wait_end_of_query", "1")
		q.Set("output_format_json_quote_64bit_integers", "0")
		target.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(queryCtx, http.MethodPost, target.String(), strings.NewReader(sql))
		require.NoError(t, err)
		req.SetBasicAuth(os.Getenv("TEST_PROJECTION_CLICKHOUSE_USER"), os.Getenv("TEST_PROJECTION_CLICKHOUSE_PASSWORD"))
		response, err := client.Do(req)
		require.NoError(t, err)
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		require.NoError(t, err)
		require.Less(t, len(raw), 1<<20, "readback must be complete")
		return response.StatusCode, bytes.TrimSpace(raw)
	}
	database := fmt.Sprintf("projection_recovery_%d", time.Now().UnixNano())
	code, raw := query("CREATE DATABASE " + database)
	require.Equal(t, http.StatusOK, code, string(raw))
	t.Cleanup(func() {
		code, raw := query("DROP DATABASE " + database)
		assert.Equal(t, http.StatusOK, code, string(raw))
	})
	ddl, err := os.ReadFile("../../ops/upgrade/data/clickhouse-projection.sql")
	require.NoError(t, err)
	lines := make([]string, 0)
	for line := range strings.SplitSeq(string(ddl), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			lines = append(lines, line)
		}
	}
	for sql := range strings.SplitSeq(strings.ReplaceAll(strings.Join(lines, "\n"), "newapi_analytics", database), ";") {
		if strings.TrimSpace(sql) == "" {
			continue
		}
		code, raw := query(sql)
		require.Equal(t, http.StatusOK, code, string(raw))
	}

	var phase, persisted atomic.Int32
	var confirmationsMu sync.Mutex
	confirmations := make([]map[string]any, 0, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase.Load() == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		target := *u
		target.RawQuery = r.URL.RawQuery
		payload, err := io.ReadAll(io.LimitReader(r.Body, 16385))
		if err != nil || len(payload) > 16384 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String(), bytes.NewReader(payload))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		response, err := client.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 8193))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if response.StatusCode == http.StatusOK && response.Header.Get("X-ClickHouse-Query-Id") == r.URL.Query().Get("query_id") {
			persisted.Add(1)
			confirmationsMu.Lock()
			confirmations = append(confirmations, map[string]any{"phase": phase.Load(), "requested_query_id": r.URL.Query().Get("query_id"),
				"confirmed_query_id": response.Header.Get("X-ClickHouse-Query-Id"), "status": response.StatusCode,
				"reply_dropped": phase.Load() == 1, "payload_jsonl": string(payload)})
			confirmationsMu.Unlock()
			if phase.Load() == 1 {
				// Close only after the actual ClickHouse server confirms INSERT.
				// The exporter sees an uncertain transport outcome and cannot ACK.
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close()
				}
				return
			}
		}
		for key, values := range response.Header {
			w.Header()[key] = values
		}
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(body)
	}))
	t.Cleanup(proxy.Close)
	target, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	sink, err := billingprojection.New(billingprojection.Config{
		Endpoint: proxy.URL, AllowedHostname: target.Hostname(), Database: database, Table: "billing_events",
		Namespace: "fixture", AllowLoopbackHTTP: true, Timeout: 5 * time.Second,
		Username: os.Getenv("TEST_PROJECTION_CLICKHOUSE_USER"), Password: os.Getenv("TEST_PROJECTION_CLICKHOUSE_PASSWORD"),
	})
	require.NoError(t, err)
	originals := []model.BillingProjectionEvent{
		exportTestEvent(t, db, "recovery-a"), exportTestEvent(t, db, "recovery-b"),
	}
	evidencePath := os.Getenv("TEST_PROJECTION_ACK_LOSS_EVIDENCE_JSON")
	phases := make([]map[string]any, 0, 3)
	readPG := func(table string) []string {
		t.Helper()
		rows, err := db.Raw("SELECT row_to_json(t)::text FROM (SELECT * FROM " + table + " ORDER BY request_id)t").Rows()
		require.NoError(t, err)
		defer rows.Close()
		result := make([]string, 0)
		for rows.Next() {
			var row string
			require.NoError(t, rows.Scan(&row))
			result = append(result, row)
		}
		require.NoError(t, rows.Err())
		return result
	}
	for stage := range 3 {
		phase.Store(int32(stage))
		if stage > 0 {
			// Advance only disposable fixture leases; the worker itself cannot do this.
			require.NoError(t, db.Model(&model.BillingProjectionDelivery{}).Where("sink_id = ?", "fixture").
				Updates(map[string]any{"lease_until": 1, "retry_after": 1}).Error)
		}
		result, err := exportBatch(t.Context(), db, sink, "fixture", 2, "fixture")
		require.NoError(t, err)
		status, err := model.InspectBillingProjectionDelivery(t.Context(), db, "fixture", sink.DestinationHash())
		require.NoError(t, err)
		if stage < 2 {
			assert.Equal(t, exportResult{Claimed: 2, Deferred: 2}, result)
			assert.EqualValues(t, 2, status.Pending)
			assert.Zero(t, status.Acknowledged)
		} else {
			assert.Equal(t, exportResult{Claimed: 2, Acknowledged: 2}, result)
			assert.Zero(t, status.Pending)
			assert.EqualValues(t, 2, status.Acknowledged)
		}
		code, raw := query("SELECT count() FROM " + database + ".billing_events FORMAT TSV")
		require.Equal(t, http.StatusOK, code, string(raw))
		assert.Equal(t, []string{"0", "2", "4"}[stage], string(raw))
		if evidencePath != "" {
			capture := map[string]any{"phase": stage, "pg_source": readPG("billing_projection_events"), "pg_deliveries": readPG("billing_projection_deliveries")}
			for _, table := range []string{"billing_events", "billing_events_current", "billing_event_conflicts"} {
				code, raw := query("SELECT * FROM " + database + "." + table + " ORDER BY request_id LIMIT 5 FORMAT JSONEachRow")
				require.Equal(t, http.StatusOK, code, string(raw))
				capture[table] = string(raw)
			}
			phases = append(phases, capture)
		}
	}
	assert.EqualValues(t, 4, persisted.Load(), "both per-row retries reached real ClickHouse twice")
	code, raw = query("SELECT count(),sum(actual_quota) FROM " + database + ".billing_events_current FORMAT TSV")
	require.Equal(t, http.StatusOK, code, string(raw))
	assert.Equal(t, "2\t28", string(raw))
	var source []model.BillingProjectionEvent
	require.NoError(t, db.Order("request_id").Find(&source).Error)
	assert.Equal(t, originals, source, "all original PG evidence and its PG projection cursor remain unchanged")
	cohort, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{
		Binding:    billingprojection.VerifyBinding{SinkID: "fixture", Namespace: "fixture", DestinationHash: sink.DestinationHash()},
		RequestIDs: []string{"recovery-a", "recovery-b"},
	})
	require.NoError(t, err)
	expected := make([]billingprojection.Event, 0, len(source))
	for _, event := range source {
		wire := billingprojection.Event{Namespace: "fixture", RequestID: event.RequestID, UserID: event.UserID,
			Source: event.Source, ActualQuota: event.ActualQuota, SettledAt: event.SettledAt, Version: event.Version}
		require.NoError(t, wire.Seal())
		expected = append(expected, wire)
	}
	code, raw = query("SELECT namespace,request_id,user_id,source,actual_quota,settled_at,version,payload_hash FROM " +
		database + ".billing_events ORDER BY request_id LIMIT 5 FORMAT JSONEachRow")
	require.Equal(t, http.StatusOK, code, string(raw))
	var observed []billingprojection.Event
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		var event billingprojection.Event
		require.NoError(t, common.Unmarshal(line, &event))
		observed = append(observed, event)
	}
	require.Len(t, observed, 4, "bounded raw read exhausts both original IDs and all replays")
	verified, err := billingprojection.VerifySample(cohort,
		billingprojection.VerifyPGRead{Observed: cohort, State: billingprojection.VerifyReadExhausted, Rows: expected},
		billingprojection.VerifyCHRead{Observed: cohort, State: billingprojection.VerifyReadExhausted, Rows: observed})
	require.NoError(t, err)
	assert.Equal(t, billingprojection.VerifyResult{ComparedIDs: 2, IdenticalCHReplays: 2}, verified)
	if evidencePath != "" {
		require.True(t, filepath.IsAbs(evidencePath))
		file, err := os.Open("/proc/self/exe")
		require.NoError(t, err)
		digest := sha256.New()
		_, err = io.Copy(digest, file)
		require.NoError(t, err)
		require.NoError(t, file.Close())
		build := ""
		if info, ok := debug.ReadBuildInfo(); ok {
			build = info.String()
		}
		var pgVersion, pgSettings string
		require.NoError(t, db.Raw("SELECT version()").Scan(&pgVersion).Error)
		require.NoError(t, db.Raw(`SELECT json_build_object('server_version_num',current_setting('server_version_num'),
 'fsync',current_setting('fsync'),'synchronous_commit',current_setting('synchronous_commit'),
 'full_page_writes',current_setting('full_page_writes'),'database',current_database(),
 'address',inet_server_addr()::text,'port',inet_server_port())::text`).Scan(&pgSettings).Error)
		code, chVersion := query("SELECT version()")
		require.Equal(t, http.StatusOK, code)
		confirmationsMu.Lock()
		artifact, err := common.Marshal(map[string]any{"schema": "projection-ack-loss-v1", "test_binary_sha256": hex.EncodeToString(digest.Sum(nil)),
			"test_build_info": build, "postgres_version": pgVersion, "postgres_settings": pgSettings, "clickhouse_version": string(chVersion),
			"controlled_fixture_leases": true, "phases": phases, "confirmed_inserts": confirmations})
		confirmationsMu.Unlock()
		require.NoError(t, err)
		output, err := os.OpenFile(evidencePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		require.NoError(t, err)
		_, err = output.Write(artifact)
		require.NoError(t, err)
		require.NoError(t, output.Close())
	}
}
