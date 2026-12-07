// Package billingprojection exports immutable, committed analytical events.
// It is not a financial ledger, tenant API, or source of settlement authority.
package billingprojection

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
var requestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

type Event struct {
	Namespace   string `json:"namespace"`
	RequestID   string `json:"request_id"`
	UserID      int    `json:"user_id"`
	Source      string `json:"source"`
	ActualQuota int64  `json:"actual_quota"`
	SettledAt   int64  `json:"settled_at"`
	Version     int    `json:"version"`
	PayloadHash string `json:"payload_hash"`
}

// Seal hashes only exported fields. In particular it must not reuse the PG
// source hash, which includes the original numeric Key ID that is NOT exported.
func (e *Event) Seal() error {
	if !identifier.MatchString(e.Namespace) || !requestID.MatchString(e.RequestID) || e.UserID <= 0 || e.ActualQuota < 0 || e.ActualQuota > int64(common.MaxQuota) || e.SettledAt <= 0 || e.Version != 1 || (e.Source != "wallet" && e.Source != "subscription" && e.Source != "lane_paid_v1") {
		return errors.New("invalid projection export event")
	}
	raw, err := common.Marshal([]any{e.Namespace, e.RequestID, e.UserID, e.Source, e.ActualQuota, e.SettledAt, e.Version})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	e.PayloadHash = hex.EncodeToString(sum[:])
	return nil
}

type Config struct {
	Endpoint          string
	AllowedHostname   string // Explicit operator allow-list, not an inferred tenant URL.
	Database          string
	Table             string
	Namespace         string
	Username          string
	Password          string
	AllowLoopbackHTTP bool                 // Never permits DNS names, including localhost.
	WriterTLS         *ClickHouseWriterTLS // nil preserves the generic compatibility transport
	Timeout           time.Duration
}

// ClickHouseWriterTLS is used by the isolated exporter qualification profile.
// The trust roots and exact leaf pin must come from a separately approved
// inventory, not the server's first response. This is transport verification,
// not an assertion about the user's grants or stored data.
type ClickHouseWriterTLS struct {
	Roots      *x509.CertPool
	LeafSHA256 [sha256.Size]byte
}

type Sink struct {
	config          Config
	endpoint        *url.URL
	client          *http.Client
	destinationHash string
}

// ClickHouseTarget is a typed, canonical identity for an explicitly configured
// analytics destination. It stores neither the endpoint nor credentials. Its
// equality does not attest to authorization, endpoint ownership or any read.
// A zero target is unqualified.
type ClickHouseTarget struct {
	namespace       string
	destinationHash string
}

func (t ClickHouseTarget) Namespace() string       { return t.namespace }
func (t ClickHouseTarget) DestinationHash() string { return t.destinationHash }
func (ClickHouseTarget) String() string            { return "ClickHouse projection target (redacted)" }
func (t ClickHouseTarget) GoString() string        { return t.String() }

// CanonicalClickHouseTarget applies exactly the existing Sink destination
// validation and digest without creating a transport, using a credential,
// reading environment configuration, or making a connection. Non-destination
// settings (credentials and timeout) are not part of the identity.
func CanonicalClickHouseTarget(c Config) (ClickHouseTarget, error) {
	_, target, err := validateClickHouseTarget(c)
	return target, err
}

func validateClickHouseTarget(c Config) (*url.URL, ClickHouseTarget, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return nil, ClickHouseTarget{}, errors.New("invalid ClickHouse endpoint")
	}
	if c.AllowedHostname == "" || !strings.EqualFold(u.Hostname(), c.AllowedHostname) {
		return nil, ClickHouseTarget{}, errors.New("ClickHouse endpoint is not explicitly allowed")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !c.AllowLoopbackHTTP || ip == nil || !ip.IsLoopback() {
			return nil, ClickHouseTarget{}, errors.New("ClickHouse requires HTTPS except explicit literal-loopback tests")
		}
	}
	if !identifier.MatchString(c.Database) || !identifier.MatchString(c.Table) || !identifier.MatchString(c.Namespace) {
		return nil, ClickHouseTarget{}, errors.New("invalid analytical namespace or table")
	}
	raw, _ := common.Marshal([]string{u.String(), c.Database, c.Table, c.Namespace})
	hash := sha256.Sum256(raw)
	return u, ClickHouseTarget{namespace: c.Namespace, destinationHash: hex.EncodeToString(hash[:])}, nil
}

func New(c Config) (*Sink, error) {
	u, target, err := validateClickHouseTarget(c)
	if err != nil {
		return nil, err
	}
	if c.Timeout <= 0 || c.Timeout > 30*time.Second {
		return nil, errors.New("ClickHouse timeout must be positive and at most 30 seconds")
	}
	var transport *http.Transport
	if c.WriterTLS != nil {
		pin := *c.WriterTLS
		port, portErr := strconv.Atoi(u.Port())
		if u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.ForceQuery ||
			portErr != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() ||
			c.AllowLoopbackHTTP || pin.Roots == nil || pin.LeafSHA256 == ([sha256.Size]byte{}) ||
			!identifier.MatchString(c.Username) || c.Username == "default" ||
			len(c.Password) < 1 || len(c.Password) > 1024 || strings.ContainsAny(c.Password, "\r\n\x00") {
			return nil, errors.New("invalid isolated ClickHouse writer trust or identity")
		}
		// Build our own transport. A cloned global transport can inherit
		// DialTLSContext or alternate-protocol hooks, which can bypass this
		// TLS configuration entirely.
		authority := net.JoinHostPort("127.0.0.1", u.Port())
		dialer := &net.Dialer{Timeout: c.Timeout}
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		transport = &http.Transport{
			Protocols:             protocols,
			DisableKeepAlives:     true,
			MaxConnsPerHost:       2,
			TLSHandshakeTimeout:   c.Timeout,
			ResponseHeaderTimeout: c.Timeout,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if network != "tcp" || addr != authority {
					return nil, errors.New("ClickHouse writer dial target is not the approved loopback authority")
				}
				return dialer.DialContext(ctx, "tcp4", authority)
			},
			TLSClientConfig: &tls.Config{
				RootCAs:    pin.Roots.Clone(),
				ServerName: u.Hostname(),
				MinVersion: tls.VersionTLS12,
				NextProtos: []string{"http/1.1"},
				VerifyConnection: func(cs tls.ConnectionState) error {
					if len(cs.VerifiedChains) == 0 || len(cs.PeerCertificates) == 0 {
						return errors.New("ClickHouse writer certificate not verified")
					}
					leaf := sha256.Sum256(cs.PeerCertificates[0].Raw)
					if subtle.ConstantTimeCompare(leaf[:], pin.LeafSHA256[:]) != 1 {
						return errors.New("ClickHouse writer certificate pin mismatch")
					}
					return nil
				},
			},
		}
		c.WriterTLS = nil // The transport owns the detached trust configuration.
	} else {
		// Preserve the legacy transport behavior and do not use environment
		// HTTP_PROXY or a credential-bearing endpoint URL.
		transport = http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.MaxIdleConns = 2
		transport.MaxIdleConnsPerHost = 2
		transport.MaxConnsPerHost = 2
	}
	client := &http.Client{Transport: transport, Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("projection redirects forbidden") }}
	return &Sink{config: c, endpoint: u, client: client, destinationHash: target.DestinationHash()}, nil
}

func (s *Sink) DestinationHash() string { return s.destinationHash }

// Insert is synchronous and at-least-once. HTTP success is accepted only with
// ClickHouse's matching query ID, never a generic proxy's empty HTTP 200. A lost
// response is ambiguous: do NOT ACK; later replay is analytical, not financial.
func (s *Sink) Insert(ctx context.Context, events []Event) error {
	if len(events) < 1 || len(events) > 128 {
		return errors.New("projection batch must contain 1 to 128 events")
	}
	var body bytes.Buffer
	for _, e := range events {
		if e.Namespace != s.config.Namespace {
			return errors.New("projection namespace mismatch")
		}
		hash := e.PayloadHash
		if err := e.Seal(); err != nil || hash != e.PayloadHash {
			return errors.New("projection payload hash mismatch")
		}
		raw, err := common.Marshal(e)
		if err != nil {
			return err
		}
		body.Write(raw)
		body.WriteByte('\n')
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return errors.New("cannot generate query identity")
	}
	queryID := "newapi_projection_" + hex.EncodeToString(random[:])
	u := *s.endpoint
	q := u.Query()
	q.Set("database", s.config.Database)
	q.Set("query", "INSERT INTO "+s.config.Table+" FORMAT JSONEachRow")
	q.Set("wait_end_of_query", "1")
	q.Set("async_insert", "0")
	q.Set("query_id", queryID)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &body)
	if err != nil {
		return errors.New("cannot create projection insert")
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if s.config.Username != "" || s.config.Password != "" {
		req.SetBasicAuth(s.config.Username, s.config.Password)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("projection insert unconfirmed; do not acknowledge")
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if err != nil || len(reply) > 8192 || resp.StatusCode != http.StatusOK || resp.Header.Get("X-ClickHouse-Query-Id") != queryID || len(bytes.TrimSpace(reply)) != 0 {
		return errors.New("projection insert not positively confirmed; do not acknowledge")
	}
	return nil
}
