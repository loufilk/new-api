package model

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestBillingAdmissionRuntimeConfigRejectsAmbiguousEpochs(t *testing.T) {
	valid := `{"version":"ordinary-wallet-v1","system_identifier":"731031921313","database_oid":4001,"login_oid":4002,"owner_oid":4003,"generation":4,"candidate_sha256":"0100000000000000000000000000000000000000000000000000000000000000","retired_login_oids":[4011,4012],"allowed_upstream_origins":["https://api.openai.com"]}`
	epoch, origins, err := parseBillingAdmissionRuntimeConfig(valid)
	require.NoError(t, err)
	require.Equal(t, accountAdmissionSourceEpochExpectation(), epoch)
	require.Equal(t, map[string]struct{}{"https://api.openai.com": {}}, origins)
	for _, raw := range []string{
		"", "null", valid + "{}", strings.Replace(valid, `"generation":4`, `"generation":4,"generation":5`, 1),
		strings.Replace(valid, `"generation":4`, `"Generation":4`, 1),
		strings.Replace(valid, `"generation":4`, `"generation":0`, 1),
		strings.Replace(valid, `"version":"ordinary-wallet-v1"`, `"version":"legacy"`, 1),
		strings.Replace(valid, `"system_identifier":"731031921313"`, `"system_identifier":"0731031921313"`, 1),
		strings.Replace(valid, `[4011,4012]`, `[4012,4011]`, 1),
		strings.Replace(valid, `[4011,4012]`, `[4002]`, 1),
		strings.Replace(valid, `[4011,4012]`, `[]`, 1),
		strings.Replace(valid, `"owner_oid":4003,`, "", 1),
		strings.Replace(valid, `"owner_oid":4003`, `"owner_oid":4003,"unknown":true`, 1),
		strings.Replace(valid, `0100000000000000000000000000000000000000000000000000000000000000`, strings.Repeat("0", 64), 1),
		strings.Replace(valid, `["https://api.openai.com"]`, `[]`, 1),
		strings.Replace(valid, `["https://api.openai.com"]`, `["https://api.openai.com","https://api.openai.com"]`, 1),
		strings.Replace(valid, `["https://api.openai.com"]`, `["http://localhost:5000"]`, 1),
	} {
		_, _, err := parseBillingAdmissionRuntimeConfig(raw)
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
	}
}

func TestBillingAdmissionRuntimeRequiresQualifiedPrimaryBeforeActivation(t *testing.T) {
	oldDB, oldKind := DB, common.MainDatabaseType()
	t.Cleanup(func() { DB = oldDB; common.SetMainDatabaseType(oldKind) })
	DB = nil
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(""))
	require.False(t, BillingAccountAdmissionRuntimeEnabled())
	actualCandidate, err := billingAdmissionRunningExecutableDigest()
	require.NoError(t, err)
	raw, err := common.Marshal(billingAdmissionRuntimeConfig{Version: "ordinary-wallet-v1",
		SystemIdentifier: "731031921313", DatabaseOID: 4001, LoginOID: 4002, OwnerOID: 4003,
		Generation: 4, CandidateSHA256: hex.EncodeToString(actualCandidate[:]), RetiredLoginOIDs: []int64{4011}, AllowedUpstreamOrigins: []string{"https://api.openai.com"}})
	require.NoError(t, err)
	require.ErrorIs(t, ConfigureBillingAccountAdmissionRuntime(string(raw)), ErrBillingAccountAdmissionUnavailable)
	require.False(t, BillingAccountAdmissionRuntimeEnabled())
}

func TestBillingAdmissionOriginsAreExplicitCanonicalAndTransportBounded(t *testing.T) {
	for _, origin := range []string{"https://api.openai.com", "https://compatible.example:8443", "https://127.0.0.1:443", "http://127.0.0.1:8181", "http://[::1]:8181"} {
		require.True(t, billingAdmissionCanonicalOrigin(origin), origin)
	}
	for _, origin := range []string{"", "https://API.openai.com", "https://api.openai.com/", "https://api.openai.com/v1",
		"http://localhost:8080", "http://api.example", "http://192.168.1.1", "http://127.1", "http://127.0.0.01", "https://api.example:0", "https://api.example:65536",
		"https://api.example:0443", "https://api.example:", "https://user:pass@api.example", "https://api.example?x=1", "https://api.example#x",
		"https://api.example.", "https://*.example", "https://[127.0.0.1]", "http://[::ffff:127.0.0.1]", "https://[fe80::1%25eth0]", "https://☃.example"} {
		require.False(t, billingAdmissionCanonicalOrigin(origin), origin)
	}
}
