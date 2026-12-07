package billingprojection

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

var ErrClickHouseReadback = errors.New("ClickHouse independent readback not confirmed")
var readbackUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var readbackVersion = regexp.MustCompile(`^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,4}\.[0-9]{1,8}$`)

// ClickHouseReadbackOptions is an explicit deployment inventory, not authority
// inferred from a request or environment. The endpoint must be the direct,
// approved HTTPS literal IP for the independently provisioned SELECT-only user.
// It must not be the writer credential, a proxy, DNS alias or remote query host.
// Zero/default options are disabled. Constructing a reader makes no connection.
// The raw table UUID/DDL hash and server UUID/version must be obtained and
// reviewed independently, never learned from a first response and trusted.
type ClickHouseReadbackOptions struct {
	Enabled           bool
	Target            Config // credentials here are forbidden; use the dedicated fields below
	SinkID            string
	Username          string
	Password          string
	Roots             *x509.CertPool
	LeafSHA256        [sha256.Size]byte
	ServerUUID        string
	ServerVersion     string
	TableUUID         string
	CreateQuerySHA256 string
}

func (ClickHouseReadbackOptions) String() string                 { return "ClickHouse readback options (redacted)" }
func (o ClickHouseReadbackOptions) MarshalJSON() ([]byte, error) { return json.Marshal(o.String()) }
func (o ClickHouseReadbackOptions) GoString() string             { return o.String() }
func (o ClickHouseReadbackOptions) Format(w fmt.State, _ rune)   { _, _ = io.WriteString(w, o.String()) }

// ClickHouseReadback has no generic query or write API and is never registered
// by gateway startup. Use only after approving its explicit isolated deployment.
// One reader permits one observation at a time; busy calls fail rather than queue.
type ClickHouseReadback struct {
	state *clickHouseReadbackClientState
}
type clickHouseReadbackClientState struct {
	options  ClickHouseReadbackOptions
	endpoint url.URL
	target   ClickHouseTarget
	busy     atomic.Bool
}

func (ClickHouseReadback) String() string               { return "ClickHouse independent reader (redacted)" }
func (r ClickHouseReadback) GoString() string           { return r.String() }
func (r ClickHouseReadback) Format(w fmt.State, _ rune) { _, _ = io.WriteString(w, r.String()) }

func NewClickHouseReadback(o ClickHouseReadbackOptions) (*ClickHouseReadback, error) {
	u, target, err := validateClickHouseTarget(o.Target)
	if err != nil || !o.Enabled || o.Target.Username != "" || o.Target.Password != "" || o.Target.AllowLoopbackHTTP ||
		u.Scheme != "https" || o.Target.Timeout <= 0 || o.Target.Timeout > clickHouseReadbackMaxTimeout ||
		!verifySinkID.MatchString(o.SinkID) || !identifier.MatchString(o.Username) || o.Username == "default" ||
		len(o.Password) < 1 || len(o.Password) > 1024 || strings.ContainsAny(o.Password, "\r\n\x00") ||
		o.Roots == nil || o.LeafSHA256 == ([sha256.Size]byte{}) || !readbackUUID.MatchString(o.ServerUUID) ||
		!readbackUUID.MatchString(o.TableUUID) || o.ServerUUID == "00000000-0000-0000-0000-000000000000" ||
		o.TableUUID == "00000000-0000-0000-0000-000000000000" || !readbackVersion.MatchString(o.ServerVersion) ||
		!verifyDestinationHash.MatchString(o.CreateQuerySHA256) {
		return nil, ErrClickHouseReadback
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || addr.IsUnspecified() || addr.IsMulticast() || addr.Zone() != "" || addr.String() != u.Hostname() {
		return nil, ErrClickHouseReadback
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() {
		return nil, ErrClickHouseReadback
	}
	o.Roots = o.Roots.Clone()
	return &ClickHouseReadback{state: &clickHouseReadbackClientState{options: o, endpoint: *u, target: target}}, nil
}

// ClickHouseReadbackCapture is locally checked transport/data only. It has no
// exported rows, no conversion to VerifyCHRead and does not implement the read
// port. A real isolated ACL/deployment qualification is still required before a
// separately reviewed integration may promote any observation. A constructor
// flag, readonly=1, pin supplied by the caller or HTTP 200 cannot do that.
type ClickHouseReadbackCapture struct {
	state *clickHouseReadbackObservation
}
type clickHouseReadbackObservation struct {
	observed       VerifyCohort
	rows           []Event
	metadataSHA256 [sha256.Size]byte
	grantsSHA256   [sha256.Size]byte
}

func (ClickHouseReadbackCapture) String() string {
	return "unqualified ClickHouse readback capture (redacted)"
}
func (c ClickHouseReadbackCapture) GoString() string           { return c.String() }
func (c ClickHouseReadbackCapture) Format(w fmt.State, _ rune) { _, _ = io.WriteString(w, c.String()) }

// CaptureRawProjectionSample performs five fixed-purpose reads: identity+table,
// own grants, raw selected rows, own grants, identity+table. ACL or DDL changes,
// uncertainty, malformed/oversize responses, cancellation and incomplete reads
// return zero evidence. No retries or fallback credentials are used. Pre/post
// checks are NOT an atomic ACL/schema snapshot or proof against a malicious DBA.
// Deployment must freeze grants/DDL for this bounded observation and prohibit
// proxy impersonation; isolated qualification must verify those prerequisites.
func (r *ClickHouseReadback) CaptureRawProjectionSample(ctx context.Context, cohort VerifyCohort) (ClickHouseReadbackCapture, error) {
	var zero ClickHouseReadbackCapture
	if r == nil || r.state == nil || ctx == nil || ctx.Err() != nil {
		return zero, ErrClickHouseReadback
	}
	s := r.state
	if !s.busy.CompareAndSwap(false, true) {
		return zero, ErrClickHouseReadback
	}
	defer s.busy.Store(false)
	if cohort.binding != (VerifyBinding{SinkID: s.options.SinkID, Namespace: s.target.Namespace(), DestinationHash: s.target.DestinationHash()}) {
		return zero, ErrClickHouseReadback
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return zero, ErrClickHouseReadback
	}
	plan, err := compileClickHouseReadback(s.options.Target, cohort, nonce)
	if err != nil {
		return zero, ErrClickHouseReadback
	}
	ctx, cancel := context.WithTimeout(ctx, s.options.Target.Timeout)
	defer cancel()
	// One private transport per observation. No inherited proxy, custom round
	// tripper, redirect, plaintext, HTTP/2, retry/reused connection or DNS lookup.
	authority := s.endpoint.Host
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxConnsPerHost: 1,
		MaxResponseHeaderBytes: 16 << 10, TLSHandshakeTimeout: s.options.Target.Timeout, ResponseHeaderTimeout: s.options.Target.Timeout,
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSClientConfig: &tls.Config{RootCAs: s.options.Roots, ServerName: s.endpoint.Hostname(), MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"},
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.VerifiedChains) == 0 || len(cs.PeerCertificates) == 0 || sha256.Sum256(cs.PeerCertificates[0].Raw) != s.options.LeafSHA256 {
					return ErrClickHouseReadback
				}
				return nil
			}},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != authority {
				return nil, ErrClickHouseReadback
			}
			return (&net.Dialer{Timeout: s.options.Target.Timeout}).DialContext(ctx, "tcp", authority)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: s.options.Target.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	metadataQuery := `SELECT currentUser() AS principal, currentRoles() AS current_roles, enabledRoles() AS enabled_roles,
 toString(getSetting('readonly')) AS readonly_mode, toString(serverUUID()) AS server_uuid, version() AS server_version,
 (SELECT groupArray(tuple(toString(uuid), engine, create_table_query)) FROM system.tables WHERE database={inspect_database:String} AND name={inspect_table:String}) AS raw_tables,
 (SELECT groupArray(tuple(toString(default_roles_all), default_roles_list, default_roles_except)) FROM system.users WHERE name=currentUser()) AS default_roles,
 (SELECT toString(count()) FROM system.row_policies) AS row_policies FORMAT JSONEachRow`
	params := map[string]string{"inspect_database": s.options.Target.Database, "inspect_table": s.options.Target.Table}
	meta, err := s.read(ctx, client, plan, metadataQuery, params, "application/x-ndjson", 64<<10)
	if err != nil || !s.validMetadata(meta) {
		return zero, ErrClickHouseReadback
	}
	grants, err := s.read(ctx, client, plan, "SHOW GRANTS FORMAT TabSeparatedRaw", nil, "text/tab-separated-values", 16<<10)
	if err != nil || !s.validGrants(grants) {
		return zero, ErrClickHouseReadback
	}
	frame, err := s.fetch(ctx, client, plan, plan.state.query, plan.state.params, clickHouseReadbackMaxBytes, plan.state.queryID)
	if err != nil {
		return zero, ErrClickHouseReadback
	}
	capture, err := scanClickHouseReadbackFrame(ctx, plan, frame)
	if err != nil || capture.state == nil {
		return zero, ErrClickHouseReadback
	}
	afterGrants, err := s.read(ctx, client, plan, "SHOW GRANTS FORMAT TabSeparatedRaw", nil, "text/tab-separated-values", 16<<10)
	if err != nil || !s.validGrants(afterGrants) || string(grants) != string(afterGrants) {
		return zero, ErrClickHouseReadback
	}
	afterMeta, err := s.read(ctx, client, plan, metadataQuery, params, "application/x-ndjson", 64<<10)
	if err != nil || !s.validMetadata(afterMeta) || string(meta) != string(afterMeta) || ctx.Err() != nil {
		return zero, ErrClickHouseReadback
	}
	observed, err := NewVerifyCohort(VerifyOptions{Binding: VerifyBinding{SinkID: s.options.SinkID, Namespace: s.target.Namespace(), DestinationHash: s.target.DestinationHash()}, RequestIDs: plan.state.cohort.RequestIDs()})
	if err != nil {
		return zero, ErrClickHouseReadback
	}
	return ClickHouseReadbackCapture{state: &clickHouseReadbackObservation{observed: observed, rows: slices.Clone(capture.state.rows), metadataSHA256: sha256.Sum256(meta), grantsSHA256: sha256.Sum256(grants)}}, nil
}

// read is private and used only for the two hardcoded metadata/grants queries.
func (s *clickHouseReadbackClientState) read(ctx context.Context, c *http.Client, p clickHouseReadbackPlan, query string, params map[string]string, media string, limit int) ([]byte, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, ErrClickHouseReadback
	}
	id := clickHouseReadbackQueryIDPrefix + hex.EncodeToString(nonce[:])
	f, err := s.fetch(ctx, c, p, query, params, limit, id)
	if err != nil || !validClickHouseReadbackHeaders(f.state, id) {
		return nil, ErrClickHouseReadback
	}
	got, options, err := mime.ParseMediaType(f.state.contentTypes[0])
	if err != nil || got != media || len(options) > 1 || len(options) == 1 && !strings.EqualFold(options["charset"], "utf-8") {
		return nil, ErrClickHouseReadback
	}
	return f.state.body, nil
}

func (s *clickHouseReadbackClientState) fetch(ctx context.Context, c *http.Client, p clickHouseReadbackPlan, query string, params map[string]string, limit int, id string) (frame clickHouseReadbackFrame, resultErr error) {
	if !clickHouseReadbackBudget(ctx, p.state.timeout) {
		return frame, ErrClickHouseReadback
	}
	u := s.endpoint
	values := make(url.Values, len(p.state.settings)+len(params)+2)
	for k, v := range p.state.settings {
		values.Set(k, v)
	}
	for k, v := range params {
		values.Set("param_"+k, v)
	}
	values.Set("query", query)
	values.Set("query_id", id)
	u.RawQuery = values.Encode()
	if len(u.RequestURI()) > 32<<10 {
		return frame, ErrClickHouseReadback
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return frame, ErrClickHouseReadback
	}
	req.SetBasicAuth(s.options.Username, s.options.Password)
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.Do(req)
	if err != nil {
		return frame, ErrClickHouseReadback
	}
	defer func() {
		if closeErr := resp.Body.Close(); resultErr == nil && (closeErr != nil || ctx.Err() != nil) {
			frame, resultErr = clickHouseReadbackFrame{}, ErrClickHouseReadback
		}
	}()
	if resp.TLS == nil || resp.Uncompressed || resp.StatusCode != http.StatusOK || resp.ContentLength > int64(limit) {
		return frame, ErrClickHouseReadback
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(body) > limit || resp.ContentLength >= 0 && resp.ContentLength != int64(len(body)) || len(resp.Trailer) != 0 || ctx.Err() != nil {
		return frame, ErrClickHouseReadback
	}
	frame = clickHouseReadbackFrame{state: &clickHouseReadbackFrameState{status: resp.StatusCode, queryIDs: resp.Header.Values("X-ClickHouse-Query-Id"), contentTypes: resp.Header.Values("Content-Type"), encodings: resp.Header.Values("Content-Encoding"), exceptions: resp.Header.Values("X-ClickHouse-Exception-Code"), body: body}}
	return frame, nil
}

func (s *clickHouseReadbackClientState) validMetadata(raw []byte) bool {
	fields, ok := clickHouseReadbackObject(raw, []string{"principal", "current_roles", "enabled_roles", "readonly_mode", "server_uuid", "server_version", "raw_tables", "default_roles", "row_policies"})
	if !ok || !clickHouseReadbackLiteral(fields["principal"], s.options.Username) || !clickHouseReadbackLiteral(fields["readonly_mode"], "1") ||
		!clickHouseReadbackLiteral(fields["server_uuid"], s.options.ServerUUID) || !clickHouseReadbackLiteral(fields["server_version"], s.options.ServerVersion) || !clickHouseReadbackLiteral(fields["row_policies"], "0") {
		return false
	}
	for _, k := range []string{"current_roles", "enabled_roles"} {
		var roles []string
		if json.Unmarshal(fields[k], &roles) != nil || roles == nil || len(roles) != 0 {
			return false
		}
	}
	var defaults [][]json.RawMessage
	if json.Unmarshal(fields["default_roles"], &defaults) != nil || len(defaults) != 1 || len(defaults[0]) != 3 || !clickHouseReadbackLiteral(defaults[0][0], "0") {
		return false
	}
	for _, raw := range defaults[0][1:] {
		var roles []string
		if json.Unmarshal(raw, &roles) != nil || roles == nil || len(roles) != 0 {
			return false
		}
	}
	var tables [][]string
	if json.Unmarshal(fields["raw_tables"], &tables) != nil || len(tables) != 1 || len(tables[0]) != 3 || tables[0][0] != s.options.TableUUID || tables[0][1] != "MergeTree" {
		return false
	}
	digest := sha256.Sum256([]byte(tables[0][2]))
	// The reviewed DDL hash pins more than an engine name (schema, TTL,
	// projection definitions and database object); never auto-learn this hash.
	return hex.EncodeToString(digest[:]) == s.options.CreateQuerySHA256
}

func (s *clickHouseReadbackClientState) validGrants(raw []byte) bool {
	if len(raw) == 0 || raw[len(raw)-1] != '\n' || strings.ContainsAny(string(raw), "\r\x00\t") {
		return false
	}
	expected := map[string]bool{
		s.options.Target.Database + "." + s.options.Target.Table: false,
		"system.tables": false, "system.row_policies": false, "system.users": false,
	}
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\n"), "\n") {
		// Supported inventory names have no quotes/backticks. Removing only
		// backticks accepts ClickHouse's quoted/unquoted rendering, not SQL syntax.
		line = strings.ReplaceAll(line, "`", "")
		prefix, ok := strings.CutPrefix(line, "GRANT SELECT ON ")
		if !ok {
			return false
		}
		object, recipient, ok := strings.Cut(prefix, " TO ")
		if !ok || recipient != s.options.Username || seen[object] {
			return false
		}
		if _, allowed := expected[object]; !allowed {
			return false
		}
		seen[object] = true
	}
	return len(seen) == len(expected)
}
