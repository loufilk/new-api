package billingprojection

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// SOURCE ONLY, UNRUN. No test opens a socket or calls a database.
func TestCanonicalClickHouseTargetPreservesExistingDestinationHash(t *testing.T) {
	cfg := Config{Endpoint: "https://Analytics.Example:9440/", AllowedHostname: "analytics.example", Database: "analytics",
		Table: "billing_events", Namespace: "fixture_a", Username: "fixture_user", Password: "fixture_secret", Timeout: time.Second}
	proof, err := CanonicalClickHouseTarget(cfg)
	require.NoError(t, err)
	// Original fixed framing preserves endpoint case, explicit port and slash.
	want := sha256.Sum256([]byte(`["https://Analytics.Example:9440/","analytics","billing_events","fixture_a"]`))
	require.Equal(t, "fixture_a", proof.Namespace())
	require.Equal(t, hex.EncodeToString(want[:]), proof.DestinationHash())
	require.NotContains(t, fmt.Sprintf("%+v %#v", proof, proof), cfg.Endpoint)
	require.NotContains(t, fmt.Sprintf("%+v %#v", proof, proof), cfg.Password)
	require.NotContains(t, fmt.Sprintf("%+v %#v", proof, proof), proof.DestinationHash())
	originalSink, err := New(cfg)
	require.NoError(t, err)
	require.Equal(t, proof.DestinationHash(), originalSink.DestinationHash())
	cfg.Username, cfg.Password, cfg.Timeout = "", "", 0
	asReader, err := CanonicalClickHouseTarget(cfg)
	require.NoError(t, err)
	require.Equal(t, proof, asReader)
	_, err = New(cfg)
	require.Error(t, err, "the existing constructor still rejects zero timeout")
	cfg.Endpoint = "https://Analytics.Example:9440"
	withoutSlash, err := CanonicalClickHouseTarget(cfg)
	require.NoError(t, err)
	require.NotEqual(t, proof.DestinationHash(), withoutSlash.DestinationHash())
}

func TestCanonicalClickHouseTargetPreservesExistingRefusals(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Config)
	}{
		{"userinfo", func(c *Config) { c.Endpoint = "https://user:pass@analytics.example" }},
		{"query", func(c *Config) { c.Endpoint += "?query=fake" }},
		{"fragment", func(c *Config) { c.Endpoint += "#fragment" }},
		{"path", func(c *Config) { c.Endpoint += "/a" }},
		{"unapproved_host", func(c *Config) { c.AllowedHostname = "elsewhere.example" }},
		{"no_explicit_host", func(c *Config) { c.AllowedHostname = "" }},
		{"public_insecure", func(c *Config) { c.Endpoint, c.AllowLoopbackHTTP = "http://analytics.example", true }},
		{"local_dns_insecure", func(c *Config) {
			c.Endpoint, c.AllowedHostname, c.AllowLoopbackHTTP = "http://localhost:8123", "localhost", true
		}},
		{"unapproved_loopback", func(c *Config) { c.Endpoint, c.AllowedHostname = "http://127.0.0.1:8123", "127.0.0.1" }},
		{"namespace", func(c *Config) { c.Namespace = "unsafe namespace" }},
		{"database", func(c *Config) { c.Database = "wrong-database" }},
		{"table", func(c *Config) { c.Table = "broken.table" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Endpoint: "https://analytics.example", AllowedHostname: "analytics.example", Database: "analytics",
				Table: "billing_events", Namespace: "fixture_a", Timeout: time.Second}
			tc.edit(&cfg)
			proof, err := CanonicalClickHouseTarget(cfg)
			require.Error(t, err)
			require.Equal(t, ClickHouseTarget{}, proof)
			_, unchangedErr := New(cfg)
			require.EqualError(t, unchangedErr, err.Error())
		})
	}
	_, err := CanonicalClickHouseTarget(Config{Endpoint: "http://127.0.0.1:8123", AllowedHostname: "127.0.0.1", AllowLoopbackHTTP: true,
		Database: "analytics", Table: "billing_events", Namespace: "fixture_a"})
	require.NoError(t, err)
}
