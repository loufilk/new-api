package billingprojection

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Opt-in disposable CH endpoint, literal loopback only. It is NEVER executed as
// part of editing this patch. It creates and drops one unique test database.
func TestProjectionRealClickHouseReplayAndConflictingEvidence(t *testing.T) {
	endpoint := os.Getenv("TEST_PROJECTION_CLICKHOUSE_HTTP")
	if endpoint == "" {
		t.Skip("requires disposable literal-loopback ClickHouse")
	}
	u, err := url.Parse(endpoint)
	require.NoError(t, err)
	ip := net.ParseIP(u.Hostname())
	require.NotNil(t, ip)
	require.True(t, ip.IsLoopback())
	require.Contains(t, []string{"http", "https"}, u.Scheme)
	require.Empty(t, u.RawQuery)
	require.Nil(t, u.User)
	database := fmt.Sprintf("projection_test_%d", time.Now().UnixNano())
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("redirect forbidden") }}
	query := func(sql string) (int, string) {
		target := *u
		q := target.Query()
		q.Set("wait_end_of_query", "1")
		target.RawQuery = q.Encode()
		req, err := http.NewRequest(http.MethodPost, target.String(), bytes.NewBufferString(sql))
		require.NoError(t, err)
		req.SetBasicAuth(os.Getenv("TEST_PROJECTION_CLICKHOUSE_USER"), os.Getenv("TEST_PROJECTION_CLICKHOUSE_PASSWORD"))
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		require.NoError(t, err)
		return resp.StatusCode, strings.TrimSpace(string(body))
	}
	code, _ := query("CREATE DATABASE " + database)
	require.Equal(t, 200, code)
	t.Cleanup(func() { code, _ := query("DROP DATABASE " + database); require.Equal(t, 200, code) })
	ddl, err := os.ReadFile("../../ops/upgrade/data/clickhouse-projection.sql")
	require.NoError(t, err)
	lines := []string{}
	for _, line := range strings.Split(string(ddl), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			lines = append(lines, line)
		}
	}
	for _, sql := range strings.Split(strings.ReplaceAll(strings.Join(lines, "\n"), "newapi_analytics", database), ";") {
		if strings.TrimSpace(sql) != "" {
			code, _ = query(sql)
			require.Equal(t, 200, code)
		}
	}
	sink, err := New(Config{Endpoint: u.String(), AllowedHostname: u.Hostname(), Database: database, Table: "billing_events", Namespace: "isolated_a", AllowLoopbackHTTP: true, Timeout: time.Second, Username: os.Getenv("TEST_PROJECTION_CLICKHOUSE_USER"), Password: os.Getenv("TEST_PROJECTION_CLICKHOUSE_PASSWORD")})
	require.NoError(t, err)
	e := testProjectionEvent(t)
	require.NoError(t, sink.Insert(t.Context(), []Event{e}))
	require.NoError(t, sink.Insert(t.Context(), []Event{e}))
	code, body := query("SELECT count(),sum(actual_quota) FROM " + database + ".billing_events_current FORMAT TSV")
	require.Equal(t, 200, code)
	require.Equal(t, "1\t14", body)
	changed := e
	changed.ActualQuota = 15
	require.NoError(t, changed.Seal())
	require.NoError(t, sink.Insert(t.Context(), []Event{changed}))
	code, body = query("SELECT variants FROM " + database + ".billing_event_conflicts FORMAT TSV")
	require.Equal(t, 200, code)
	require.Equal(t, "2", body)
	code, _ = query("SELECT sum(actual_quota) FROM " + database + ".billing_events_current")
	require.NotEqual(t, 200, code)
	code, _ = query("SELECT count() FROM " + database + ".billing_events_current")
	require.NotEqual(t, 200, code) // Conflict gate must survive unused-column pruning.
}
