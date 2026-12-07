//go:build clickhouse_readback_real_qa

package billingprojection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// This fixture is intentionally absent from normal tests/application binaries.
// It never provisions a server, grants rights, inserts, migrates or follows a
// caller-selected network. The approved fixture must already exist on loopback.
// An explicit execution switch is NOT evidence that its ACL is qualified.
type clickHouseReadbackRealQAInventory struct {
	SourceSHA       string  `json:"source_sha"`
	Endpoint        string  `json:"endpoint"`
	Database        string  `json:"database"`
	Table           string  `json:"table"`
	Namespace       string  `json:"namespace"`
	SinkID          string  `json:"sink_id"`
	Username        string  `json:"username"`
	PasswordFile    string  `json:"password_file"`
	CAFile          string  `json:"ca_file"`
	LeafSHA256      string  `json:"leaf_sha256"`
	ServerUUID      string  `json:"server_uuid"`
	ServerVersion   string  `json:"server_version"`
	TableUUID       string  `json:"table_uuid"`
	CreateQueryHash string  `json:"create_query_sha256"`
	Expected        []Event `json:"expected_synthetic_rows"`
}

func readbackQAPrivateFile(t *testing.T, path string, cap int64) []byte {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > cap {
		t.Fatal("private fixture file missing, not owner-only regular file, or over budget")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal("private fixture file could not be opened")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, cap+1))
	if err != nil || int64(len(data)) > cap {
		t.Fatal("private fixture file read failed")
	}
	return data
}

func TestClickHouseReadbackApprovedIsolateCapture(t *testing.T) {
	if os.Getenv("NEWAPI_CH_READBACK_APPROVED_ISOLATE") != "capture-only-no-acl-claim" {
		t.Fatal("separate isolated capture approval switch is missing; no requests sent")
	}
	path := os.Getenv("NEWAPI_CH_READBACK_INVENTORY")
	if !filepath.IsAbs(path) {
		t.Fatal("absolute private inventory path required")
	}
	raw := readbackQAPrivateFile(t, path, 128<<10)
	var inv clickHouseReadbackRealQAInventory
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&inv) != nil || decoder.Decode(new(any)) != io.EOF {
		t.Fatal("invalid private inventory")
	}
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(inv.SourceSHA) || inv.SourceSHA != os.Getenv("NEWAPI_CH_READBACK_SOURCE_SHA") {
		t.Fatal("source pin missing or differs; independently check clean tree before this command")
	}
	u, err := url.Parse(inv.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		t.Fatal("only approved direct literal IPv4 loopback HTTPS is supported")
	}
	for _, name := range []string{inv.PasswordFile, inv.CAFile} {
		if name == "" || filepath.Base(name) != name || name == "." || name == ".." {
			t.Fatal("private sidecars must be basenames in inventory directory")
		}
	}
	password := readbackQAPrivateFile(t, filepath.Join(filepath.Dir(path), inv.PasswordFile), 1024)
	ca := readbackQAPrivateFile(t, filepath.Join(filepath.Dir(path), inv.CAFile), 64<<10)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("fixture trust root invalid")
	}
	pin, err := hex.DecodeString(inv.LeafSHA256)
	if err != nil || len(pin) != sha256.Size {
		t.Fatal("fixture leaf pin invalid")
	}
	var fingerprint [sha256.Size]byte
	copy(fingerprint[:], pin)
	o := ClickHouseReadbackOptions{Enabled: true,
		Target: Config{Endpoint: inv.Endpoint, AllowedHostname: "127.0.0.1", Database: inv.Database, Table: inv.Table, Namespace: inv.Namespace, Timeout: 10 * time.Second},
		SinkID: inv.SinkID, Username: inv.Username, Password: string(password), Roots: roots, LeafSHA256: fingerprint,
		ServerUUID: inv.ServerUUID, ServerVersion: inv.ServerVersion, TableUUID: inv.TableUUID, CreateQuerySHA256: inv.CreateQueryHash}
	reader, err := NewClickHouseReadback(o)
	if err != nil {
		t.Fatal("private fixture reader configuration rejected")
	}
	if len(inv.Expected) == 0 || len(inv.Expected) > VerifyMaxRequestIDs {
		t.Fatal("finite synthetic expected cohort required")
	}
	ids := make([]string, 0, len(inv.Expected))
	expected := make(map[string]Event)
	for _, row := range inv.Expected {
		if row.Namespace != inv.Namespace || !validVerificationWire(row) {
			t.Fatal("synthetic expected row invalid")
		}
		if _, duplicate := expected[row.RequestID]; duplicate {
			t.Fatal("expected cohort must contain one immutable tuple per ID")
		}
		expected[row.RequestID] = row
		ids = append(ids, row.RequestID)
	}
	cohort, err := NewVerifyCohort(VerifyOptions{Binding: VerifyBinding{SinkID: inv.SinkID, Namespace: reader.state.target.Namespace(), DestinationHash: reader.state.target.DestinationHash()}, RequestIDs: ids})
	if err != nil {
		t.Fatal("synthetic cohort rejected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	capture, err := reader.CaptureRawProjectionSample(ctx, cohort)
	if err != nil || capture.state == nil || !capture.state.observed.same(cohort) {
		t.Fatal("real isolated readback capture not confirmed")
	}
	seen := make(map[string]int)
	for _, row := range capture.state.rows {
		want, found := expected[row.RequestID]
		if !found || row != want {
			t.Fatal("raw sample contains an unexpected or conflicting synthetic tuple")
		}
		seen[row.RequestID]++
	}
	if len(seen) != len(expected) {
		t.Fatal("raw sample is missing synthetic IDs")
	}
	// Nothing in this test is a PG-authority, privilege-denial, fault/restart,
	// production readiness or capacity proof. Keep that status machine-visible.
	t.Logf("capture_only=true acl_qualified=false pg_reconciled=false synthetic_ids=%d raw_rows=%d identical_replays=%d", len(seen), len(capture.state.rows), len(capture.state.rows)-len(seen))
}
