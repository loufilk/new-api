package billingprojection

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const readbackClientFixtureDDL = "CREATE TABLE synthetic_analysis.raw_billing_events (namespace String) ENGINE = MergeTree ORDER BY namespace"

func readbackClientFixtureOptions() ClickHouseReadbackOptions {
	hash := sha256.Sum256([]byte(readbackClientFixtureDDL))
	return ClickHouseReadbackOptions{Enabled: true,
		Target: Config{Endpoint: "https://127.0.0.1:9440/", AllowedHostname: "127.0.0.1", Database: "synthetic_analysis", Table: "raw_billing_events", Namespace: "private_projection_a", Timeout: time.Second},
		SinkID: "fixture-pin", Username: "projection_reader", Password: "synthetic-secret-do-not-log",
		Roots: x509.NewCertPool(), LeafSHA256: [32]byte{1}, ServerUUID: "12345678-1234-4234-9234-123456789012",
		ServerVersion: "26.3.1.1", TableUUID: "22345678-1234-4234-9234-123456789012", CreateQuerySHA256: hex.EncodeToString(hash[:])}
}

func readbackClientFixtureMetadata(o ClickHouseReadbackOptions) map[string]any {
	return map[string]any{"principal": o.Username, "current_roles": []string{}, "enabled_roles": []string{},
		"readonly_mode": "1", "server_uuid": o.ServerUUID, "server_version": o.ServerVersion,
		"raw_tables":    [][]string{{o.TableUUID, "MergeTree", readbackClientFixtureDDL}},
		"default_roles": []any{[]any{"0", []string{}, []string{}}}, "row_policies": "0"}
}

func readbackClientFixtureGrants(o ClickHouseReadbackOptions) string {
	return "GRANT SELECT ON synthetic_analysis.raw_billing_events TO " + o.Username + "\n" +
		"GRANT SELECT ON system.tables TO " + o.Username + "\n" +
		"GRANT SELECT ON system.users TO " + o.Username + "\n" +
		"GRANT SELECT ON system.row_policies TO " + o.Username + "\n"
}

// These tests are source-only guards: the constructor has no dial/probe. They
// do not establish that a real ClickHouse server enforces the intended ACL.
func TestClickHouseIndependentReaderConfigurationFailsClosedWithoutIO(t *testing.T) {
	for name, edit := range map[string]func(*ClickHouseReadbackOptions){
		"default-off":      func(o *ClickHouseReadbackOptions) { o.Enabled = false },
		"writer-name":      func(o *ClickHouseReadbackOptions) { o.Target.Username = "writer" },
		"writer-password":  func(o *ClickHouseReadbackOptions) { o.Target.Password = "writer" },
		"unbounded":        func(o *ClickHouseReadbackOptions) { o.Target.Timeout = 0 },
		"long-budget":      func(o *ClickHouseReadbackOptions) { o.Target.Timeout = 11 * time.Second },
		"default-user":     func(o *ClickHouseReadbackOptions) { o.Username = "default" },
		"missing-user":     func(o *ClickHouseReadbackOptions) { o.Username = "" },
		"missing-password": func(o *ClickHouseReadbackOptions) { o.Password = "" },
		"header-injection": func(o *ClickHouseReadbackOptions) { o.Password = "x\r\ny" },
		"missing-ca":       func(o *ClickHouseReadbackOptions) { o.Roots = nil },
		"missing-pin":      func(o *ClickHouseReadbackOptions) { o.LeafSHA256 = [32]byte{} },
		"missing-server":   func(o *ClickHouseReadbackOptions) { o.ServerUUID = "" },
		"zero-table":       func(o *ClickHouseReadbackOptions) { o.TableUUID = "00000000-0000-0000-0000-000000000000" },
		"missing-version":  func(o *ClickHouseReadbackOptions) { o.ServerVersion = "" },
		"missing-ddl":      func(o *ClickHouseReadbackOptions) { o.CreateQuerySHA256 = "" },
		"missing-sink":     func(o *ClickHouseReadbackOptions) { o.SinkID = "" },
		"dns": func(o *ClickHouseReadbackOptions) {
			o.Target.Endpoint = "https://example.invalid:9440/"
			o.Target.AllowedHostname = "example.invalid"
		},
		"no-port":  func(o *ClickHouseReadbackOptions) { o.Target.Endpoint = "https://127.0.0.1/" },
		"bad-port": func(o *ClickHouseReadbackOptions) { o.Target.Endpoint = "https://127.0.0.1:65536/" },
		"http": func(o *ClickHouseReadbackOptions) {
			o.Target.Endpoint = "http://127.0.0.1:9440/"
			o.Target.AllowLoopbackHTTP = true
		},
		"query-override": func(o *ClickHouseReadbackOptions) { o.Target.Endpoint += "?role=writer" },
		"path":           func(o *ClickHouseReadbackOptions) { o.Target.Endpoint += "dynamic" },
		"unspecified": func(o *ClickHouseReadbackOptions) {
			o.Target.Endpoint = "https://0.0.0.0:9440/"
			o.Target.AllowedHostname = "0.0.0.0"
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := readbackClientFixtureOptions()
			edit(&o)
			r, err := NewClickHouseReadback(o)
			require.ErrorIs(t, err, ErrClickHouseReadback)
			require.Nil(t, r)
		})
	}
	r, err := NewClickHouseReadback(readbackClientFixtureOptions())
	require.NoError(t, err)
	require.NotNil(t, r.state)
}

func TestClickHouseIndependentReaderMetadataRequiresExplicitIdentityRolesAndRawDDL(t *testing.T) {
	o := readbackClientFixtureOptions()
	r, err := NewClickHouseReadback(o)
	require.NoError(t, err)
	good, err := json.Marshal(readbackClientFixtureMetadata(o))
	require.NoError(t, err)
	require.True(t, r.state.validMetadata(good))
	for name, edit := range map[string]func(map[string]any){
		"wrong-principal":       func(m map[string]any) { m["principal"] = "writer" },
		"readonly-not-identity": func(m map[string]any) { m["readonly_mode"] = "0" },
		"readonly-two":          func(m map[string]any) { m["readonly_mode"] = "2" },
		"active-role":           func(m map[string]any) { m["current_roles"] = []string{"reader"} },
		"inherited-role":        func(m map[string]any) { m["enabled_roles"] = []string{"writer"} },
		"null-roles":            func(m map[string]any) { m["current_roles"] = nil },
		"default-all":           func(m map[string]any) { m["default_roles"] = []any{[]any{"1", []string{}, []string{}}} },
		"default-list":          func(m map[string]any) { m["default_roles"] = []any{[]any{"0", []string{"reader"}, []string{}}} },
		"default-except":        func(m map[string]any) { m["default_roles"] = []any{[]any{"0", []string{}, []string{"writer"}}} },
		"missing-default":       func(m map[string]any) { delete(m, "default_roles") },
		"duplicate-user": func(m map[string]any) {
			m["default_roles"] = []any{[]any{"0", []string{}, []string{}}, []any{"0", []string{}, []string{}}}
		},
		"policy":          func(m map[string]any) { m["row_policies"] = "1" },
		"other-server":    func(m map[string]any) { m["server_uuid"] = "33345678-1234-4234-9234-123456789012" },
		"other-version":   func(m map[string]any) { m["server_version"] = "26.3.1.2" },
		"missing-table":   func(m map[string]any) { m["raw_tables"] = [][]string{} },
		"aggregated-view": func(m map[string]any) { m["raw_tables"] = [][]string{{o.TableUUID, "View", readbackClientFixtureDDL}} },
		"replacement-engine": func(m map[string]any) {
			m["raw_tables"] = [][]string{{o.TableUUID, "ReplacingMergeTree", readbackClientFixtureDDL}}
		},
		"same-name-other-table": func(m map[string]any) {
			m["raw_tables"] = [][]string{{o.ServerUUID, "MergeTree", readbackClientFixtureDDL}}
		},
		"ddl-changed": func(m map[string]any) {
			m["raw_tables"] = [][]string{{o.TableUUID, "MergeTree", readbackClientFixtureDDL + " TTL now()"}}
		},
		"extra-field": func(m map[string]any) { m["trust_me"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			m := readbackClientFixtureMetadata(o)
			edit(m)
			b, err := json.Marshal(m)
			require.NoError(t, err)
			require.False(t, r.state.validMetadata(b))
		})
	}
	require.False(t, r.state.validMetadata(append(append([]byte{}, good...), good...)))
	duplicate := strings.Replace(string(good), `"principal":`, `"principal":"projection_reader","principal":`, 1)
	require.False(t, r.state.validMetadata([]byte(duplicate)))
}

func TestClickHouseIndependentReaderOwnGrantsRejectWriteRoleAndBroadAuthority(t *testing.T) {
	o := readbackClientFixtureOptions()
	r, err := NewClickHouseReadback(o)
	require.NoError(t, err)
	good := readbackClientFixtureGrants(o)
	require.True(t, r.state.validGrants([]byte(good)))
	quoted := strings.ReplaceAll(good, "system.tables", "`system`.`tables`")
	require.True(t, r.state.validGrants([]byte(quoted)))
	for name, bad := range map[string]string{
		"write":                good + "GRANT INSERT ON synthetic_analysis.raw_billing_events TO projection_reader\n",
		"all":                  good + "GRANT ALL ON *.* TO projection_reader\n",
		"role":                 good + "GRANT reader_role TO projection_reader\n",
		"inactive-writer-role": good + "GRANT writer_role TO projection_reader\n",
		"grant-option":         strings.Replace(good, "TO projection_reader", "TO projection_reader WITH GRANT OPTION", 1),
		"broad-select":         strings.Replace(good, "system.tables", "system.*", 1),
		"columns":              strings.Replace(good, "SELECT ON", "SELECT(namespace) ON", 1),
		"other-user":           strings.ReplaceAll(good, "TO projection_reader", "TO default"),
		"missing":              strings.Replace(good, "GRANT SELECT ON system.users TO projection_reader\n", "", 1),
		"duplicate":            good + "GRANT SELECT ON system.tables TO projection_reader\n",
		"partial":              strings.TrimSuffix(good, "\n"),
		"unexpected-extra":     good + "GRANT SELECT ON system.processes TO projection_reader\n",
		"multiple-objects":     strings.Replace(good, "system.tables", "system.tables, system.processes", 1),
		"empty":                "",
	} {
		t.Run(name, func(t *testing.T) { require.False(t, r.state.validGrants([]byte(bad))) })
	}
}

func TestClickHouseIndependentReaderRejectsBeforeDialAndRedacts(t *testing.T) {
	o := readbackClientFixtureOptions()
	r, err := NewClickHouseReadback(o)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []context.Context{nil, ctx, context.Background()} {
		got, err := r.CaptureRawProjectionSample(c, VerifyCohort{})
		require.ErrorIs(t, err, ErrClickHouseReadback)
		require.Nil(t, got.state)
	}
	_, implementsPort := any(r).(VerifyCHReadPort)
	require.False(t, implementsPort)
	_, captureIsEvidence := any(ClickHouseReadbackCapture{}).(VerifyCHRead)
	require.False(t, captureIsEvidence)
	r.state.busy.Store(true)
	got, err := r.CaptureRawProjectionSample(context.Background(), VerifyCohort{})
	require.ErrorIs(t, err, ErrClickHouseReadback)
	require.Nil(t, got.state)
	for _, v := range []any{o, &o, r, *r} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			out := fmt.Sprintf(format, v)
			require.NotContains(t, out, o.Password)
			require.NotContains(t, out, o.Target.Endpoint)
		}
		out, err := json.Marshal(v)
		require.NoError(t, err)
		require.NotContains(t, string(out), o.Password)
	}
}
