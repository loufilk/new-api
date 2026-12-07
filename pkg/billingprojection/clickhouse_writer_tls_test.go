package billingprojection

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProjectionPinnedWriterRequiresExactIsolatedTarget(t *testing.T) {
	valid := Config{
		Endpoint: "https://127.0.0.1:8443/", AllowedHostname: "127.0.0.1",
		Database: "analytics", Table: "billing_events", Namespace: "isolated_a",
		Username: "projection_writer", Password: "synthetic_secret", Timeout: time.Second,
		WriterTLS: &ClickHouseWriterTLS{Roots: x509.NewCertPool(), LeafSHA256: [sha256.Size]byte{1}},
	}
	sink, err := New(valid)
	require.NoError(t, err)
	legacy := valid
	legacy.WriterTLS = nil
	legacySink, err := New(legacy)
	require.NoError(t, err)
	require.Equal(t, legacySink.DestinationHash(), sink.DestinationHash(), "trust does not change sink binding bytes")

	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"plaintext", func(c *Config) { c.Endpoint = "http://127.0.0.1:8443/"; c.AllowLoopbackHTTP = true }},
		{"remote", func(c *Config) { c.Endpoint = "https://192.0.2.1:8443/"; c.AllowedHostname = "192.0.2.1" }},
		{"dns", func(c *Config) { c.Endpoint = "https://localhost:8443/"; c.AllowedHostname = "localhost" }},
		{"implicit-port", func(c *Config) { c.Endpoint = "https://127.0.0.1/" }},
		{"query-marker", func(c *Config) { c.Endpoint += "?" }},
		{"loopback-http-flag", func(c *Config) { c.AllowLoopbackHTTP = true }},
		{"blank-role", func(c *Config) { c.Username = "" }},
		{"default-role", func(c *Config) { c.Username = "default" }},
		{"empty-password", func(c *Config) { c.Password = "" }},
		{"invalid-password", func(c *Config) { c.Password = "line\nbreak" }},
		{"no-roots", func(c *Config) { c.WriterTLS.Roots = nil }},
		{"no-pin", func(c *Config) { c.WriterTLS.LeafSHA256 = [sha256.Size]byte{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			trust := *c.WriterTLS
			c.WriterTLS = &trust
			tc.change(&c)
			_, err := New(c)
			require.Error(t, err)
		})
	}
}

func TestProjectionPinnedWriterAuthenticatesTLSBeforeDelivering(t *testing.T) {
	var correctCalls, allCalls atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allCalls.Add(1)
		user, pass, ok := r.BasicAuth()
		if r.TLS != nil && r.Method == http.MethodPost && ok && user == "projection_writer" && pass == "synthetic_secret" {
			correctCalls.Add(1)
		}
		w.Header().Set("X-ClickHouse-Query-Id", r.URL.Query().Get("query_id"))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	pin := sha256.Sum256(server.Certificate().Raw)
	config := Config{
		Endpoint: server.URL, AllowedHostname: "127.0.0.1",
		Database: "analytics", Table: "billing_events", Namespace: "isolated_a",
		Username: "projection_writer", Password: "synthetic_secret", Timeout: 2 * time.Second,
		WriterTLS: &ClickHouseWriterTLS{Roots: roots, LeafSHA256: pin},
	}
	events := []Event{testProjectionEvent(t)}
	wrongPin := pin
	wrongPin[0] ^= 1
	for _, trust := range []ClickHouseWriterTLS{
		{Roots: roots, LeafSHA256: wrongPin},
		{Roots: x509.NewCertPool(), LeafSHA256: pin},
	} {
		wrong := config
		wrong.WriterTLS = &trust
		sink, err := New(wrong)
		require.NoError(t, err)
		require.ErrorContains(t, sink.Insert(t.Context(), events), "do not acknowledge")
	}
	require.Zero(t, allCalls.Load(), "wrong chain or pin must not send an application request")
	sink, err := New(config)
	require.NoError(t, err)
	require.NoError(t, sink.Insert(t.Context(), events))
	require.EqualValues(t, 1, allCalls.Load())
	require.EqualValues(t, 1, correctCalls.Load())
}

type inertPinnedWriterDefaultTransport struct{}

func (inertPinnedWriterDefaultTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("inert replacement default transport")
}

func TestProjectionPinnedWriterOwnsTransportDespiteReplacedDefault(t *testing.T) {
	// These cases are intentionally not parallel: the default is process-wide.
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	inertDial := func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("inert replacement dial hook")
	}
	poisoned := &http.Transport{
		DialContext:    inertDial,
		DialTLSContext: inertDial,
		DialTLS: func(string, string) (net.Conn, error) {
			return nil, errors.New("inert replacement TLS dial hook")
		},
		Proxy: http.ProxyFromEnvironment,
	}
	poisoned.RegisterProtocol("https", inertPinnedWriterDefaultTransport{})

	for _, replacement := range []http.RoundTripper{inertPinnedWriterDefaultTransport{}, poisoned} {
		http.DefaultTransport = replacement
		sink, err := New(Config{
			Endpoint: "https://127.0.0.1:8443/", AllowedHostname: "127.0.0.1",
			Database: "analytics", Table: "billing_events", Namespace: "isolated_a",
			Username: "projection_writer", Password: "synthetic_secret", Timeout: time.Second,
			WriterTLS: &ClickHouseWriterTLS{Roots: x509.NewCertPool(), LeafSHA256: [sha256.Size]byte{1}},
		})
		require.NoError(t, err)
		transport, ok := sink.client.Transport.(*http.Transport)
		require.True(t, ok)
		require.NotSame(t, poisoned, transport)
		require.Nil(t, transport.Proxy)
		require.Nil(t, transport.DialTLSContext)
		require.Nil(t, transport.DialTLS)
		require.Nil(t, transport.TLSNextProto)
		require.NotNil(t, transport.TLSClientConfig)
		require.NotNil(t, transport.TLSClientConfig.VerifyConnection)
		require.False(t, transport.TLSClientConfig.InsecureSkipVerify)
		require.NotNil(t, transport.Protocols)
		require.True(t, transport.Protocols.HTTP1())
		require.False(t, transport.Protocols.HTTP2())
		require.False(t, transport.Protocols.UnencryptedHTTP2())

		// All three attempts must reject before dialing. No listener, I/O,
		// network request or call against the approved address is needed.
		for _, target := range [][2]string{
			{"tcp", "127.0.0.1:8444"}, {"tcp", "192.0.2.1:8443"}, {"udp", "127.0.0.1:8443"},
		} {
			conn, err := transport.DialContext(t.Context(), target[0], target[1])
			require.ErrorContains(t, err, "not the approved loopback authority")
			require.Nil(t, conn)
		}
	}
}
