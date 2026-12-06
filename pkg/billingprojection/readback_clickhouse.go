package billingprojection

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	clickHouseReadbackRowSentinel   = VerifyMaxCHRows + 1
	clickHouseReadbackMaxBytes      = 2 << 20
	clickHouseReadbackMaxTimeout    = 10 * time.Second
	clickHouseReadbackMaxMediaType  = 256
	clickHouseReadbackQueryIDPrefix = "newapi_projection_verify_"
	clickHouseReadbackQueryIDLength = len(clickHouseReadbackQueryIDPrefix) + 32
)

var (
	errClickHouseReadbackPlan     = errors.New("invalid ClickHouse readback plan")
	errClickHouseReadbackBudget   = errors.New("ClickHouse readback requires a live bounded observation")
	errClickHouseReadbackFrame    = errors.New("ClickHouse readback response not structurally confirmed")
	errClickHouseReadbackOverflow = errors.New("ClickHouse readback sample exceeded its completeness bound")
	errClickHouseReadbackRow      = errors.New("ClickHouse readback row malformed or out of cohort")
)

// clickHouseReadbackPlan is a private inert query description, not a client,
// credential, authority or read receipt. The separately enabled client can send
// it only to its pinned target; the compiler itself has no I/O. Keep parameters
// separate from SQL so they cannot change the selected expressions or query.
// Do not log/serialize this value or take its presence as ACL evidence.
type clickHouseReadbackPlan struct {
	state *clickHouseReadbackPlanState
}

type clickHouseReadbackPlanState struct {
	target   ClickHouseTarget
	cohort   VerifyCohort
	queryID  string
	query    string
	params   map[string]string
	settings map[string]string
	timeout  time.Duration
}

func (clickHouseReadbackPlan) String() string     { return "ClickHouse readback plan (redacted)" }
func (p clickHouseReadbackPlan) GoString() string { return p.String() }
func (p clickHouseReadbackPlan) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, p.String())
}

// compileClickHouseReadback intentionally accepts no credentials, transport or
// ambient configuration. The supplied nonce must eventually be unique per
// authorized read; correlation is not authentication. The canonical compiler
// validates the exact existing writer target identity without using its client.
func compileClickHouseReadback(config Config, cohort VerifyCohort, nonce [16]byte) (clickHouseReadbackPlan, error) {
	if config.Username != "" || config.Password != "" || config.Timeout <= 0 || config.Timeout > clickHouseReadbackMaxTimeout ||
		nonce == ([16]byte{}) || len(cohort.ids) < 1 || len(cohort.ids) > VerifyMaxRequestIDs {
		return clickHouseReadbackPlan{}, errClickHouseReadbackPlan
	}
	cohort, err := NewVerifyCohort(VerifyOptions{Binding: cohort.binding, RequestIDs: cohort.ids})
	if err != nil {
		return clickHouseReadbackPlan{}, errClickHouseReadbackPlan
	}
	target, err := CanonicalClickHouseTarget(config)
	if err != nil || target.Namespace() != cohort.binding.Namespace || target.DestinationHash() != cohort.binding.DestinationHash {
		return clickHouseReadbackPlan{}, errClickHouseReadbackPlan
	}
	params := make(map[string]string, len(cohort.ids)+1)
	params["sample_namespace"] = target.Namespace()
	idParameters := make([]string, 0, len(cohort.ids))
	for i, id := range cohort.ids {
		name := "sample_id_" + strconv.Itoa(i)
		params[name] = id
		idParameters = append(idParameters, "{"+name+":String}")
	}
	// CanonicalClickHouseTarget already validated the database and table
	// identifiers using the same strict ASCII grammar as the writer. Quote just
	// those identifiers; never substitute payload or namespace text into SQL.
	query := "SELECT namespace, request_id, user_id, source, actual_quota, settled_at, version, payload_hash FROM `" +
		config.Database + "`.`" + config.Table + "` WHERE namespace = {sample_namespace:String} AND request_id IN (" +
		strings.Join(idParameters, ", ") + ") LIMIT " + strconv.Itoa(clickHouseReadbackRowSentinel) + " FORMAT JSON"
	return clickHouseReadbackPlan{state: &clickHouseReadbackPlanState{
		target: target, cohort: cohort, queryID: clickHouseReadbackQueryIDPrefix + hex.EncodeToString(nonce[:]),
		query: query, params: params, timeout: config.Timeout,
		settings: map[string]string{
			"readonly": "1", "wait_end_of_query": "1", "use_query_cache": "0",
			"max_execution_time": "10", "timeout_overflow_mode": "throw",
			"max_rows_to_read": "1000000", "max_bytes_to_read": "67108864", "read_overflow_mode": "throw",
			"max_result_rows":  strconv.Itoa(clickHouseReadbackRowSentinel),
			"max_result_bytes": strconv.Itoa(clickHouseReadbackMaxBytes), "result_overflow_mode": "throw",
			"output_format_json_quote_64bit_integers": "1",
		},
	}}, nil
}

// clickHouseReadbackFrame is a private offline capture. A future network
// adapter must bound header and body collection before allocating this value,
// use verified framing and record all duplicate headers, and sanitize errors.
// The evidence here cannot independently prove the endpoint or permission set.
type clickHouseReadbackFrame struct {
	state *clickHouseReadbackFrameState
}

type clickHouseReadbackFrameState struct {
	status       int
	queryIDs     []string
	contentTypes []string
	encodings    []string
	exceptions   []string
	body         []byte
}

func (clickHouseReadbackFrame) String() string     { return "ClickHouse readback frame (redacted)" }
func (f clickHouseReadbackFrame) GoString() string { return f.String() }
func (f clickHouseReadbackFrame) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, f.String())
}

// clickHouseReadbackCapture is intentionally not a VerifyCHRead and exposes
// neither rows nor a qualification/conversion operation. Sensitive values in
// every outer readback handle are one pointer deeper even if fmt skips methods
// for invalid verbs. Do not unwrap for logging, serialization or reflection.
type clickHouseReadbackCapture struct {
	state *clickHouseReadbackCaptureState
}

type clickHouseReadbackCaptureState struct {
	rows []Event
}

func (clickHouseReadbackCapture) String() string {
	return "ClickHouse readback capture (unqualified; redacted)"
}
func (c clickHouseReadbackCapture) GoString() string { return c.String() }
func (c clickHouseReadbackCapture) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, c.String())
}

// scanClickHouseReadbackFrame parses the exact bounded JSON envelope and
// preserves all typed raw tuples, including duplicates and conflicting variants.
// It deliberately never sets Observed or Exhausted: neither a correctly formed
// reply nor a matching query-ID header proves the endpoint/raw table, actual
// SELECT-only credential, transport integrity or exhaustive read. Consequently
// its opaque unqualified result is not a VerifySample input, and this type
// implements no live read port.
func scanClickHouseReadbackFrame(ctx context.Context, compiled clickHouseReadbackPlan, captured clickHouseReadbackFrame) (clickHouseReadbackCapture, error) {
	plan := compiled.state
	if plan == nil || len(plan.queryID) != clickHouseReadbackQueryIDLength || len(plan.cohort.ids) == 0 || plan.timeout <= 0 || plan.timeout > clickHouseReadbackMaxTimeout {
		return clickHouseReadbackCapture{}, errClickHouseReadbackPlan
	}
	if !clickHouseReadbackBudget(ctx, plan.timeout) {
		return clickHouseReadbackCapture{}, errClickHouseReadbackBudget
	}
	frame := captured.state
	if !validClickHouseReadbackHeaders(frame, plan.queryID) {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	contentType, params, err := mime.ParseMediaType(frame.contentTypes[0])
	if err != nil || contentType != "application/json" || len(params) > 1 || len(params) == 1 && !strings.EqualFold(params["charset"], "utf-8") {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	if len(frame.body) > clickHouseReadbackMaxBytes {
		return clickHouseReadbackCapture{}, errClickHouseReadbackOverflow
	}
	if !utf8.Valid(frame.body) {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	fields, ok := clickHouseReadbackObject(frame.body, []string{"meta", "data", "rows"}, "rows_before_limit_at_least", "statistics")
	if !ok || !validClickHouseReadbackMetadata(fields["meta"]) || !validClickHouseReadbackStatistics(fields["statistics"]) {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	count, err := decodeClickHouseReadbackUint(fields["rows"], false, 64)
	if err != nil {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	if count >= clickHouseReadbackRowSentinel {
		return clickHouseReadbackCapture{}, errClickHouseReadbackOverflow
	}
	if raw := fields["rows_before_limit_at_least"]; raw != nil {
		beforeLimit, err := decodeClickHouseReadbackUint(raw, false, 64)
		if err != nil {
			return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
		}
		if beforeLimit > count {
			return clickHouseReadbackCapture{}, errClickHouseReadbackOverflow
		}
		if beforeLimit != count {
			return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
		}
	}
	ids := make(map[string]struct{}, len(plan.cohort.ids))
	for _, id := range plan.cohort.ids {
		ids[id] = struct{}{}
	}
	rows := make([]Event, 0, int(count))
	err = scanClickHouseReadbackArray(fields["data"], clickHouseReadbackRowSentinel, func(raw json.RawMessage) error {
		if !clickHouseReadbackBudget(ctx, plan.timeout) {
			return errClickHouseReadbackBudget
		}
		if len(rows) >= VerifyMaxCHRows {
			return errClickHouseReadbackOverflow
		}
		row, err := decodeClickHouseReadbackRow(raw)
		if err != nil {
			return err
		}
		if _, selected := ids[row.RequestID]; !selected || row.Namespace != plan.target.Namespace() {
			return errClickHouseReadbackRow
		}
		rows = append(rows, row) // no dedupe or filtering of same-ID variants
		return nil
	})
	if err != nil {
		return clickHouseReadbackCapture{}, err
	}
	if uint64(len(rows)) != count {
		return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
	}
	if !clickHouseReadbackBudget(ctx, plan.timeout) {
		return clickHouseReadbackCapture{}, errClickHouseReadbackBudget
	}
	return clickHouseReadbackCapture{state: &clickHouseReadbackCaptureState{rows: rows}}, nil
}

func validClickHouseReadbackHeaders(frame *clickHouseReadbackFrameState, queryID string) bool {
	// Count first, then check lengths before examining raw header bytes. Never
	// parse/reprint an unbounded header, an exception, or duplicate values.
	if frame == nil || frame.status != 200 || len(frame.exceptions) != 0 ||
		len(frame.queryIDs) != 1 || len(frame.queryIDs[0]) != clickHouseReadbackQueryIDLength || frame.queryIDs[0] != queryID ||
		len(frame.contentTypes) != 1 || len(frame.contentTypes[0]) == 0 || len(frame.contentTypes[0]) > clickHouseReadbackMaxMediaType ||
		len(frame.encodings) > 1 {
		return false
	}
	const identity = "identity"
	return len(frame.encodings) == 0 || len(frame.encodings[0]) == len(identity) && frame.encodings[0] == identity
}

func clickHouseReadbackBudget(ctx context.Context, max time.Duration) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	deadline, ok := ctx.Deadline()
	remaining := time.Until(deadline)
	return ok && remaining > 0 && remaining <= max
}

// The normal decoder's map/struct unmarshalling silently accepts duplicate
// fields. Check every exact field name and the full document instead.
func clickHouseReadbackObject(raw []byte, required []string, optional ...string) (map[string]json.RawMessage, bool) {
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		allowed[key] = true
	}
	for _, key := range optional {
		allowed[key] = true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	fields := make(map[string]json.RawMessage, len(required)+len(optional))
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || !allowed[key] || fields[key] != nil {
			return nil, false
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, false
		}
		fields[key] = value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	for _, key := range required {
		if fields[key] == nil {
			return nil, false
		}
	}
	return fields, true
}

func scanClickHouseReadbackArray(raw []byte, limit int, visit func(json.RawMessage) error) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return errClickHouseReadbackFrame
	}
	for i := 0; d.More(); i++ {
		if i >= limit {
			return errClickHouseReadbackOverflow
		}
		var row json.RawMessage
		if err := d.Decode(&row); err != nil {
			return errClickHouseReadbackFrame
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim(']') {
		return errClickHouseReadbackFrame
	}
	if _, err := d.Token(); err != io.EOF {
		return errClickHouseReadbackFrame
	}
	return nil
}

var clickHouseReadbackColumnNames = [...]string{"namespace", "request_id", "user_id", "source", "actual_quota", "settled_at", "version", "payload_hash"}
var clickHouseReadbackColumnTypes = [...]string{"LowCardinality(String)", "String", "UInt64", "LowCardinality(String)", "Int64", "Int64", "UInt32", "FixedString(64)"}

func validClickHouseReadbackMetadata(raw []byte) bool {
	i := 0
	err := scanClickHouseReadbackArray(raw, len(clickHouseReadbackColumnNames), func(raw json.RawMessage) error {
		fields, ok := clickHouseReadbackObject(raw, []string{"name", "type"})
		if !ok || !clickHouseReadbackLiteral(fields["name"], clickHouseReadbackColumnNames[i]) ||
			!clickHouseReadbackLiteral(fields["type"], clickHouseReadbackColumnTypes[i]) {
			return errClickHouseReadbackFrame
		}
		i++
		return nil
	})
	return err == nil && i == len(clickHouseReadbackColumnNames)
}

func validClickHouseReadbackStatistics(raw []byte) bool {
	if raw == nil {
		return true
	}
	fields, ok := clickHouseReadbackObject(raw, []string{"elapsed", "rows_read", "bytes_read"})
	if !ok {
		return false
	}
	// Operational statistics are not an accounting or completeness measure.
	// Reject malformed fields, but neither trust nor expose the values.
	var elapsed float64
	if err := json.Unmarshal(fields["elapsed"], &elapsed); err != nil || bytes.Equal(fields["elapsed"], []byte("null")) || elapsed < 0 {
		return false
	}
	_, rowsErr := decodeClickHouseReadbackUint(fields["rows_read"], false, 64)
	_, bytesErr := decodeClickHouseReadbackUint(fields["bytes_read"], false, 64)
	return rowsErr == nil && bytesErr == nil
}

func clickHouseReadbackLiteral(raw []byte, expected string) bool {
	var value string
	return json.Unmarshal(raw, &value) == nil && value == expected
}

func decodeClickHouseReadbackUint(raw []byte, quoted bool, bits int) (uint64, error) {
	word := string(raw)
	if quoted {
		// Require canonical literal quoted decimal: no escapes, signs, space,
		// defaulting, exponent, null or lossy float conversion.
		if len(word) < 3 || word[0] != '"' || word[len(word)-1] != '"' {
			return 0, errClickHouseReadbackRow
		}
		word = word[1 : len(word)-1]
	}
	if len(word) < 1 || len(word) > 20 || len(word) > 1 && word[0] == '0' {
		return 0, errClickHouseReadbackRow
	}
	for i := range len(word) {
		if word[i] < '0' || word[i] > '9' {
			return 0, errClickHouseReadbackRow
		}
	}
	value, err := strconv.ParseUint(word, 10, bits)
	if err != nil {
		return 0, errClickHouseReadbackRow
	}
	return value, nil
}

func decodeClickHouseReadbackRow(raw []byte) (Event, error) {
	fields, ok := clickHouseReadbackObject(raw, clickHouseReadbackColumnNames[:])
	if !ok {
		return Event{}, errClickHouseReadbackRow
	}
	var row Event
	for _, item := range []struct {
		name string
		out  *string
	}{
		{"namespace", &row.Namespace}, {"request_id", &row.RequestID}, {"source", &row.Source}, {"payload_hash", &row.PayloadHash},
	} {
		if err := json.Unmarshal(fields[item.name], item.out); err != nil {
			return Event{}, errClickHouseReadbackRow
		}
	}
	user, e1 := decodeClickHouseReadbackUint(fields["user_id"], true, strconv.IntSize-1)
	actual, e2 := decodeClickHouseReadbackUint(fields["actual_quota"], true, 63)
	settled, e3 := decodeClickHouseReadbackUint(fields["settled_at"], true, 63)
	version, e4 := decodeClickHouseReadbackUint(fields["version"], false, 31)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		return Event{}, errClickHouseReadbackRow
	}
	row.UserID, row.ActualQuota, row.SettledAt, row.Version = int(user), int64(actual), int64(settled), int(version)
	if !validVerificationWire(row) {
		return Event{}, errClickHouseReadbackRow
	}
	return row, nil
}
