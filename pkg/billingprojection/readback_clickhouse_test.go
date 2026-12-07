package billingprojection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readbackTestPlan(t *testing.T) (Config, VerifyCohort, clickHouseReadbackPlan) {
	t.Helper()
	config := Config{Endpoint: "https://isolated-read-fixture.invalid/", AllowedHostname: "isolated-read-fixture.invalid", Database: "synthetic_analysis", Table: "raw_billing_events", Namespace: "private_projection_a", Timeout: 5 * time.Second}
	target, err := CanonicalClickHouseTarget(config)
	if err != nil {
		t.Fatal("invalid synthetic target")
	}
	cohort, err := NewVerifyCohort(VerifyOptions{Binding: VerifyBinding{SinkID: "fixture-pin", Namespace: target.Namespace(), DestinationHash: target.DestinationHash()}, RequestIDs: []string{"private-Z-468", "private-A-523"}})
	if err != nil {
		t.Fatal("invalid synthetic cohort")
	}
	plan, err := compileClickHouseReadback(config, cohort, [16]byte{1})
	if err != nil {
		t.Fatal("invalid synthetic plan")
	}
	return config, cohort, plan
}

func TestClickHouseReadbackCompilesOnlyAnInertBoundRawQuery(t *testing.T) {
	config, cohort, plan := readbackTestPlan(t)
	want := "SELECT namespace, request_id, user_id, source, actual_quota, settled_at, version, payload_hash FROM `synthetic_analysis`.`raw_billing_events` WHERE namespace = {sample_namespace:String} AND request_id IN ({sample_id_0:String}, {sample_id_1:String}) LIMIT 4097 FORMAT JSON"
	if plan.state.query != want || plan.state.params["sample_namespace"] != config.Namespace || plan.state.params["sample_id_0"] != "private-A-523" || plan.state.params["sample_id_1"] != "private-Z-468" || len(plan.state.params) != 3 {
		t.Fatal("readback must use fixed raw query and separate canonical typed parameters")
	}
	if plan.state.settings["readonly"] != "1" || plan.state.settings["wait_end_of_query"] != "1" || plan.state.settings["use_query_cache"] != "0" ||
		plan.state.settings["timeout_overflow_mode"] != "throw" || plan.state.settings["read_overflow_mode"] != "throw" || plan.state.settings["result_overflow_mode"] != "throw" {
		t.Fatal("readback plan permits mutation, cache or partial success")
	}
	if len(cohort.RequestIDs()) != 2 || plan.state.timeout != config.Timeout || !plan.state.cohort.same(cohort) || !strings.HasPrefix(plan.state.queryID, "newapi_projection_verify_") {
		t.Fatal("compiled context does not match bounded explicit selection")
	}
	for _, edit := range []func(*Config){
		func(c *Config) { c.Username = "private-writer-user" },
		func(c *Config) { c.Password = "private-writer-pass" },
		func(c *Config) { c.Endpoint = "https://u:p@isolated-read-fixture.invalid/" },
		func(c *Config) { c.Database = "synthetic_analysis;DROP" },
		func(c *Config) { c.Table = "raw_billing_events`" },
		func(c *Config) { c.Table = "different_table" },
		func(c *Config) { c.Namespace = "some_other_namespace" },
		func(c *Config) { c.Timeout = 0 },
		func(c *Config) { c.Timeout = 11 * time.Second },
	} {
		bad := config
		edit(&bad)
		if p, err := compileClickHouseReadback(bad, cohort, [16]byte{1}); !errors.Is(err, errClickHouseReadbackPlan) || p.state != nil {
			t.Fatal("invalid or differently bound configuration produced a plan")
		}
	}
	if _, err := compileClickHouseReadback(config, VerifyCohort{}, [16]byte{1}); !errors.Is(err, errClickHouseReadbackPlan) {
		t.Fatal("unbound plan unexpectedly compiled")
	}
	if _, err := compileClickHouseReadback(config, cohort, [16]byte{}); !errors.Is(err, errClickHouseReadbackPlan) {
		t.Fatal("empty correlation nonce unexpectedly compiled")
	}
}

func readbackTestRow(t *testing.T, namespace, id string, amount int64) (Event, string) {
	t.Helper()
	row := Event{Namespace: namespace, RequestID: id, UserID: 73, Source: "wallet", ActualQuota: amount, SettledAt: 1764547501, Version: 1}
	if err := row.Seal(); err != nil {
		t.Fatal("invalid wire fixture")
	}
	wire := fmt.Sprintf(`{"namespace":%q,"request_id":%q,"user_id":%q,"source":%q,"actual_quota":%q,"settled_at":%q,"version":%d,"payload_hash":%q}`,
		row.Namespace, row.RequestID, strconv.Itoa(row.UserID), row.Source, strconv.FormatInt(row.ActualQuota, 10), strconv.FormatInt(row.SettledAt, 10), row.Version, row.PayloadHash)
	return row, wire
}

func readbackTestFrame(t *testing.T, plan clickHouseReadbackPlan, rows ...string) clickHouseReadbackFrame {
	t.Helper()
	metadata := make([]map[string]string, 0, len(clickHouseReadbackColumnNames))
	for i, name := range clickHouseReadbackColumnNames {
		metadata = append(metadata, map[string]string{"name": name, "type": clickHouseReadbackColumnTypes[i]})
	}
	meta, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal("invalid metadata fixture")
	}
	payload := fmt.Sprintf(`{"meta":%s,"data":[%s],"rows":%d,"rows_before_limit_at_least":%d,"statistics":{"elapsed":0.02,"rows_read":7,"bytes_read":777}}`, meta, strings.Join(rows, ","), len(rows), len(rows))
	return clickHouseReadbackFrame{state: &clickHouseReadbackFrameState{status: 200, queryIDs: []string{plan.state.queryID}, contentTypes: []string{"application/json; charset=UTF-8"}, body: []byte(payload)}}
}

func TestClickHouseReadbackPreservesVariantsWithoutQualifyingEvidence(t *testing.T) {
	config, cohort, plan := readbackTestPlan(t)
	first, a := readbackTestRow(t, config.Namespace, "private-A-523", 0)
	second, z := readbackTestRow(t, config.Namespace, "private-Z-468", int64(common.MaxQuota)-1)
	changed, variant := readbackTestRow(t, config.Namespace, "private-Z-468", int64(common.MaxQuota))
	frame := readbackTestFrame(t, plan, z, a, a, variant)
	ctx, done := context.WithTimeout(context.Background(), time.Second)
	defer done()
	captured, err := scanClickHouseReadbackFrame(ctx, plan, frame)
	if err != nil || captured.state == nil || len(captured.state.rows) != 4 {
		t.Fatal("complete envelope must preserve the raw captured rows")
	}
	if _, ok := any(captured).(VerifyCHRead); ok {
		t.Fatal("offline capture must not be a qualified comparison input")
	}
	if _, ok := any(&captured).(VerifyCHReadPort); ok {
		t.Fatal("offline capture must not implement the live read port")
	}
	rows := captured.state.rows
	if rows[0] != second || rows[1] != first || rows[2] != first || rows[3] != changed {
		t.Fatal("lossy numeric decoding, filtering or same-ID deduplication detected")
	}
	// Test-only synthetic trust. There is deliberately no production method
	// to convert a capture into read evidence or authorize these rows.
	source := VerifyPGRead{Observed: cohort, State: VerifyReadExhausted, Rows: []Event{first, second}}
	fixtureRead := VerifyCHRead{Observed: cohort, State: VerifyReadExhausted, Rows: rows}
	if got, err := VerifySample(cohort, source, fixtureRead); !errors.Is(err, ErrVerifyConflict) || got != (VerifyResult{}) {
		t.Fatal("same-ID variant was lost in readback")
	}
}

func TestClickHouseReadbackPreservesLargeIntegerIdentity(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("64-bit account identifiers require a 64-bit host")
	}
	largeUserID := int64(9007199254740993)
	row := testProjectionEvent(t)
	row.UserID = int(largeUserID)
	require.NoError(t, row.Seal())
	wire := fmt.Sprintf(`{"namespace":%q,"request_id":%q,"user_id":%q,"source":%q,"actual_quota":%q,"settled_at":%q,"version":%d,"payload_hash":%q}`,
		row.Namespace, row.RequestID, strconv.FormatInt(largeUserID, 10), row.Source,
		strconv.FormatInt(row.ActualQuota, 10), strconv.FormatInt(row.SettledAt, 10), row.Version, row.PayloadHash)
	got, err := decodeClickHouseReadbackRow([]byte(wire))
	require.NoError(t, err)
	assert.Equal(t, row, got, "identifier above float64's exact integer range must not round")
}

func TestClickHouseReadbackRefusesAmbiguousOrIncompleteFrames(t *testing.T) {
	config, _, plan := readbackTestPlan(t)
	_, a := readbackTestRow(t, config.Namespace, "private-A-523", 17)
	_, otherID := readbackTestRow(t, config.Namespace, "unselected-1", 17)
	_, otherNamespace := readbackTestRow(t, "another_scope", "private-A-523", 17)
	for _, tc := range []struct {
		name string
		edit func(*clickHouseReadbackFrameState)
		want error
	}{
		{"absent query id", func(f *clickHouseReadbackFrameState) { f.queryIDs = nil }, errClickHouseReadbackFrame},
		{"wrong query id", func(f *clickHouseReadbackFrameState) { f.queryIDs = []string{"other"} }, errClickHouseReadbackFrame},
		{"duplicated query id", func(f *clickHouseReadbackFrameState) { f.queryIDs = append(f.queryIDs, f.queryIDs[0]) }, errClickHouseReadbackFrame},
		{"oversize query id", func(f *clickHouseReadbackFrameState) { f.queryIDs = []string{strings.Repeat("q", 1024)} }, errClickHouseReadbackFrame},
		{"error status", func(f *clickHouseReadbackFrameState) { f.status = 500 }, errClickHouseReadbackFrame},
		{"missing content type", func(f *clickHouseReadbackFrameState) { f.contentTypes = nil }, errClickHouseReadbackFrame},
		{"duplicate content type", func(f *clickHouseReadbackFrameState) { f.contentTypes = append(f.contentTypes, f.contentTypes[0]) }, errClickHouseReadbackFrame},
		{"oversize content type", func(f *clickHouseReadbackFrameState) {
			f.contentTypes = []string{"application/json; charset=" + strings.Repeat("c", clickHouseReadbackMaxMediaType)}
		}, errClickHouseReadbackFrame},
		{"wrong content type", func(f *clickHouseReadbackFrameState) { f.contentTypes = []string{"text/html"} }, errClickHouseReadbackFrame},
		{"unexpected compression", func(f *clickHouseReadbackFrameState) { f.encodings = []string{"gzip"} }, errClickHouseReadbackFrame},
		{"oversize encoding", func(f *clickHouseReadbackFrameState) { f.encodings = []string{strings.Repeat("e", 1024)} }, errClickHouseReadbackFrame},
		{"duplicate encoding", func(f *clickHouseReadbackFrameState) { f.encodings = []string{"identity", "identity"} }, errClickHouseReadbackFrame},
		{"exception header", func(f *clickHouseReadbackFrameState) { f.exceptions = []string{"private-exception"} }, errClickHouseReadbackFrame},
		{"late exception suffix", func(f *clickHouseReadbackFrameState) { f.body = append(f.body, []byte("\nCode: private-exception")...) }, errClickHouseReadbackFrame},
		{"two envelopes", func(f *clickHouseReadbackFrameState) { f.body = append(f.body, f.body...) }, errClickHouseReadbackFrame},
		{"missing footer", func(f *clickHouseReadbackFrameState) { f.body = f.body[:len(f.body)-1] }, errClickHouseReadbackFrame},
		{"zero body", func(f *clickHouseReadbackFrameState) { f.body = nil }, errClickHouseReadbackFrame},
		{"oversized body", func(f *clickHouseReadbackFrameState) { f.body = make([]byte, clickHouseReadbackMaxBytes+1) }, errClickHouseReadbackOverflow},
		{"duplicate root field", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"rows":1`, `"rows":1,"rows":1`, 1))
		}, errClickHouseReadbackFrame},
		{"row count mismatch", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"rows":1`, `"rows":2`, 1))
		}, errClickHouseReadbackFrame},
		{"unreported before limit rows", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"rows_before_limit_at_least":1`, `"rows_before_limit_at_least":3`, 1))
		}, errClickHouseReadbackOverflow},
		{"overflow sentinel", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"rows":1`, `"rows":4097`, 1))
		}, errClickHouseReadbackOverflow},
		{"wrong schema", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"UInt64"`, `"String"`, 1))
		}, errClickHouseReadbackFrame},
		{"wrong numeric shape", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"user_id":"73"`, `"user_id":73`, 1))
		}, errClickHouseReadbackRow},
		{"wrapped ID overflow", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"user_id":"73"`, `"user_id":"18446744073709551615"`, 1))
		}, errClickHouseReadbackRow},
		{"duplicate wire field", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"user_id":"73"`, `"user_id":"73","user_id":"73"`, 1))
		}, errClickHouseReadbackRow},
		{"stale wire hash", func(f *clickHouseReadbackFrameState) {
			f.body = []byte(strings.Replace(string(f.body), `"actual_quota":"17"`, `"actual_quota":"18"`, 1))
		}, errClickHouseReadbackRow},
		{"outside id", func(f *clickHouseReadbackFrameState) { *f = *readbackTestFrame(t, plan, otherID).state }, errClickHouseReadbackRow},
		{"outside namespace", func(f *clickHouseReadbackFrameState) { *f = *readbackTestFrame(t, plan, otherNamespace).state }, errClickHouseReadbackRow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := readbackTestFrame(t, plan, a)
			tc.edit(frame.state)
			ctx, done := context.WithTimeout(context.Background(), time.Second)
			defer done()
			out, err := scanClickHouseReadbackFrame(ctx, plan, frame)
			if !errors.Is(err, tc.want) || out.state != nil {
				t.Fatalf("malformed/incomplete capture unexpectedly admitted: error=%v", err)
			}
		})
	}
}

func TestClickHouseReadbackObservationBudgetAndRedaction(t *testing.T) {
	config, _, plan := readbackTestPlan(t)
	_, row := readbackTestRow(t, config.Namespace, "private-A-523", 17)
	frame := readbackTestFrame(t, plan, row)
	expired, stop := context.WithTimeout(context.Background(), 0)
	defer stop()
	unbounded, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, ctx := range []context.Context{nil, context.Background(), expired, unbounded} {
		if _, err := scanClickHouseReadbackFrame(ctx, plan, frame); !errors.Is(err, errClickHouseReadbackBudget) {
			t.Fatal("missing, expired or oversized budget unexpectedly passed")
		}
	}
	bounded, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	capture, err := scanClickHouseReadbackFrame(bounded, plan, frame)
	if err != nil || capture.state == nil {
		t.Fatal("redaction fixture did not capture rows")
	}
	private := []string{config.Namespace, "private-A-523", plan.state.queryID, plan.state.query,
		plan.state.target.DestinationHash(), capture.state.rows[0].PayloadHash, row}
	for _, value := range []any{plan, &plan, frame, &frame, capture, &capture} {
		var diagnostics []string
		for _, format := range []string{"%v", "%+v", "%#v", "%p", "%w"} {
			diagnostics = append(diagnostics, fmt.Sprintf(format, value))
		}
		wrapVerb := "%w"
		diagnostics = append(diagnostics, fmt.Errorf(wrapVerb, value).Error())
		for _, summary := range diagnostics {
			for _, secret := range private {
				if strings.Contains(summary, secret) {
					t.Fatal("direct or bad-verb description leaked private material")
				}
			}
		}
	}
}
