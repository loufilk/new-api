// billing-history-inventory is an explicit isolated read-only inventory, never
// a startup hook, migration, recovery executor or archive tool.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
)

const (
	inventoryAddress   = "127.0.0.1:55486"
	inventoryHost      = "127.0.0.1"
	inventoryPGPort    = 55486
	inventoryDatabase  = "newapi_billing_history_inventory_fixture"
	inventoryRole      = "newapi_billing_history_inventory_ro"
	inventoryPGVersion = 180006
	inventoryFlag      = "--isolated-pg18.6"
	inventoryMarker    = "newapi-billing-history-inventory-fixture-v1"
)

func main() { os.Exit(runInventoryCommand()) }

func runInventoryCommand() int {
	if len(os.Args) != 2 || os.Args[1] != inventoryFlag {
		fmt.Fprintln(os.Stderr, "explicit isolated PostgreSQL 18.6 inventory flag required")
		return 2
	}
	revision := cleanVCSRevision()
	cfg, err := inventoryPGConfig(os.Environ(), os.Getenv("NEWAPI_HISTORY_INVENTORY_PASSWORD"),
		os.Getenv("NEWAPI_HISTORY_INVENTORY_TLS_CA_PEM"), os.Getenv("NEWAPI_HISTORY_INVENTORY_TLS_LEAF_SHA256"))
	if revision == "" || err != nil {
		fmt.Fprintln(os.Stderr, "isolated inventory configuration unavailable")
		return 2
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(root, 12*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "isolated inventory unavailable")
		return 1
	}
	defer conn.Close(ctx)
	out, err := readInventory(ctx, conn, revision)
	if err != nil || ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "isolated inventory unavailable; no result published")
		return 1
	}
	raw, err := common.Marshal(out)
	if err != nil {
		return 1
	}
	if _, err := os.Stdout.Write(append(raw, '\n')); err != nil {
		return 1
	}
	return 0
}

func cleanVCSRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var revision, modified string
	for _, item := range info.Settings {
		switch item.Key {
		case "vcs.revision":
			revision = item.Value
		case "vcs.modified":
			modified = item.Value
		}
	}
	raw, err := hex.DecodeString(revision)
	if err != nil || len(raw) != 20 || hex.EncodeToString(raw) != revision || modified != "false" {
		return ""
	}
	return revision
}

func inventoryPGConfig(env []string, password, caPEM, leafHex string) (*pgx.ConnConfig, error) {
	// This private helper receives the actual process environment. No libpq
	// service, password/certificate file, arbitrary DSN, tunnel passthrough,
	// local socket, or connection fallback is available to this CLI.
	for _, item := range env {
		key, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(strings.ToUpper(key), "PG") || strings.EqualFold(key, "SQL_DSN") {
			return nil, errInventory
		}
	}
	if len(password) == 0 || len(password) > 256 || strings.ContainsRune(password, 0) || len(caPEM) == 0 || len(caPEM) > 16384 {
		return nil, errInventory
	}
	pin, err := hex.DecodeString(leafHex)
	if err != nil || len(pin) != sha256.Size || hex.EncodeToString(pin) != leafHex || bytes.Equal(pin, make([]byte, sha256.Size)) {
		return nil, errInventory
	}
	caText := bytes.TrimSpace([]byte(caPEM))
	if !bytes.HasPrefix(caText, []byte("-----BEGIN CERTIFICATE-----")) {
		return nil, errInventory
	}
	block, suffix := pem.Decode(caText)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(suffix)) != 0 || len(block.Headers) != 0 {
		return nil, errInventory
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !ca.IsCA || !ca.BasicConstraintsValid {
		return nil, errInventory
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	// Parse this constant solely to initialize pgx. The placeholder prevents a
	// passfile read. TLS is set below, before any dial or credentials are sent.
	cfg, err := pgx.ParseConfig("host=127.0.0.1 port=55486 dbname=newapi_billing_history_inventory_fixture user=newapi_billing_history_inventory_ro password=offline-placeholder sslmode=disable")
	if err != nil || cfg.Host != inventoryHost || cfg.Port != inventoryPGPort || cfg.Database != inventoryDatabase || cfg.User != inventoryRole || len(cfg.Fallbacks) != 0 {
		return nil, errInventory
	}
	cfg.Password = password
	cfg.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: inventoryHost, RootCAs: roots,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || len(state.VerifiedChains) == 0 {
				return errInventory
			}
			observed := sha256.Sum256(state.PeerCertificates[0].Raw)
			if !bytes.Equal(observed[:], pin) {
				return errInventory
			}
			return nil
		}}
	cfg.SSLNegotiation = "postgres"
	cfg.SSLCertMode = "disable"
	cfg.RequireAuth = "scram-sha-256"
	cfg.ChannelBinding = "require"
	cfg.ConnectTimeout = 2 * time.Second
	cfg.MaxProtocolMessageBodyLen = 32 << 10
	cfg.RuntimeParams = map[string]string{
		"application_name": "newapi_billing_history_inventory_qa", "client_encoding": "UTF8", "search_path": "pg_catalog", "default_transaction_read_only": "on",
		"statement_timeout": "5000", "lock_timeout": "1000", "idle_in_transaction_session_timeout": "3000",
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) {
		if host != inventoryHost {
			return nil, errInventory
		}
		return []string{inventoryHost}, nil
	}
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if (network != "tcp" && network != "tcp4") || addr != inventoryAddress {
			return nil, errInventory
		}
		d := net.Dialer{Timeout: 2 * time.Second}
		return d.DialContext(ctx, "tcp4", inventoryAddress)
	}
	return cfg, nil
}
