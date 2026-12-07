package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func fundedLaneManifestShapeFixture(t *testing.T) (fundedLaneServiceConfig, string) {
	t.Helper()
	config := fundedLaneServiceConfig{Runtime: model.FundedLaneRuntimeConfig{Version: "funded-lane-v1", SystemIdentifier: "12345", DatabaseOID: 11,
		LoginOID: 12, OwnerOID: 13, Generation: 1, CandidateSHA256: strings.Repeat("a", 64), RetiredLoginOIDs: []int64{14}},
		UserIDs: []int{21}, RequestConnections: 4, ControlConnections: 2,
		Providers: []FundedLaneProviderQualification{{ID: "fixture", EvidenceSHA256: strings.Repeat("b", 64), EvidenceReference: "shape-test",
			Protocol: "native-openai-text-bounded-v1", ChannelID: 1, Origin: "https://shape.example", Model: "gpt-4o-mini",
			CredentialSHA256: strings.Repeat("c", 64), Organization: "", BillingPolicyVersion: "fixture-v1", MaxBilledInput: 40, MaxBilledOutput: 10}}}
	raw, err := common.Marshal(config)
	require.NoError(t, err)
	return config, string(raw)
}

func TestFundedLaneManifestExactShape(t *testing.T) {
	expected, raw := fundedLaneManifestShapeFixture(t)
	got, err := decodeFundedLaneServiceConfig(raw)
	require.NoError(t, err)
	require.Equal(t, expected, got, "pure shape parsing must not need an installed epoch or configured origin")
	// Business bounds stay in the existing startup qualification. In particular,
	// a syntactically valid but empty roster is not silently filled with defaults.
	parsed, err := decodeFundedLaneServiceConfig(strings.Replace(raw, `"user_ids":[21]`, `"user_ids":[]`, 1))
	require.NoError(t, err)
	require.Empty(t, parsed.UserIDs)
}

func TestFundedLaneManifestRejectsAmbiguousOrIncompleteObjects(t *testing.T) {
	_, raw := fundedLaneManifestShapeFixture(t)
	tests := []struct {
		name, before, after string
	}{
		{"top_alias", `"runtime":`, `"Runtime":`},
		{"runtime_alias", `"database_oid":`, `"Database_OID":`},
		{"provider_alias", `"credential_sha256":`, `"Credential_SHA256":`},
		{"duplicate_top", `"trace":false`, `"trace":true,"trace":false`},
		{"duplicate_runtime", `"generation":1`, `"generation":2,"generation":1`},
		{"duplicate_provider_identity", `"id":"fixture"`, `"id":"other","id":"fixture"`},
		{"duplicate_provider_ceiling", `"max_billed_input_tokens":40`, `"max_billed_input_tokens":1,"max_billed_input_tokens":40`},
		{"unknown_top", `"trace":false`, `"trace":false,"extra":1`},
		{"unknown_runtime", `"generation":1`, `"generation":1,"extra":1`},
		{"unknown_provider", `"id":"fixture"`, `"id":"fixture","extra":1`},
		{"missing_top", `,"trace":false`, ``},
		{"missing_runtime", `,"owner_oid":13`, ``},
		{"missing_provider", `,"organization":""`, ``},
		{"null_top_scalar", `"trace":false`, `"trace":null`},
		{"null_runtime_scalar", `"generation":1`, `"generation":null`},
		{"null_provider_scalar", `"organization":""`, `"organization":null`},
		{"null_user_array", `"user_ids":[21]`, `"user_ids":null`},
		{"null_user_member", `"user_ids":[21]`, `"user_ids":[null]`},
		{"null_retired_array", `"retired_login_oids":[14]`, `"retired_login_oids":null`},
		{"null_retired_member", `"retired_login_oids":[14]`, `"retired_login_oids":[null]`},
		{"wrong_integer_type", `"request_connections":4`, `"request_connections":"4"`},
		{"fractional_integer", `"max_billed_input_tokens":40`, `"max_billed_input_tokens":40.5`},
		{"wrong_boolean_type", `"trace":false`, `"trace":"false"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Contains(t, raw, test.before)
			changed := strings.Replace(raw, test.before, test.after, 1)
			_, err := decodeFundedLaneServiceConfig(changed)
			require.Error(t, err)
		})
	}
	fields, err := paidLaneJSONFields([]byte(raw))
	require.NoError(t, err)
	for _, test := range []struct{ key, value string }{{"runtime", "null"}, {"runtime", "[]"}, {"providers", "null"}, {"providers", "{}"}, {"providers", "[null]"}, {"providers", "[{}]"}} {
		t.Run(test.key+"_"+test.value, func(t *testing.T) {
			copyFields := make(map[string]common.RawMessage, len(fields))
			for key, value := range fields {
				copyFields[key] = value
			}
			copyFields[test.key] = common.RawMessage(test.value)
			changed, err := common.Marshal(copyFields)
			require.NoError(t, err)
			_, err = decodeFundedLaneServiceConfig(string(changed))
			require.Error(t, err)
		})
	}
	for _, changed := range []string{"", "null", "[]", raw + `{}`, strings.Repeat(" ", 128<<10) + raw} {
		_, err := decodeFundedLaneServiceConfig(changed)
		require.Error(t, err)
	}
}
