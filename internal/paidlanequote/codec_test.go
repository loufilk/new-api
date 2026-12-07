package paidlanequote

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Codec fixtures are not PostgreSQL execution or quote-bound certification.
func fixture() Quote {
	return Quote{Version: 1, Model: "model", Group: "group", GroupConfigVersion: 4,
		ChannelID: 2, ModelRatio: 2, CompletionRatio: 3, GroupRatio: .5,
		OutputLimit: 10, OutboundDigest: sha256.Sum256([]byte("synthetic-final-body"))}
}

func TestVersionTwoInputContractAndVersionOneStrictness(t *testing.T) {
	legacy, oldDigest, err := Canonical(fixture())
	require.NoError(t, err)
	require.NotContains(t, string(legacy), "input_limit")
	require.NotContains(t, string(legacy), "provider_contract_digest")
	q := fixture()
	q.Version = 2
	q.InputLimit = 4096
	q.ProviderContractDigest = strings.Repeat("a", 64)
	wire, digest, err := Canonical(q)
	require.NoError(t, err)
	require.NotEqual(t, oldDigest, digest)
	decoded, err := Decode(wire)
	require.NoError(t, err)
	require.Equal(t, q, decoded)
	for _, mutate := range []func(*Quote){func(v *Quote) { v.InputLimit++ }, func(v *Quote) { v.ProviderContractDigest = strings.Repeat("b", 64) }} {
		changed := q
		mutate(&changed)
		_, changedDigest, e := Canonical(changed)
		require.NoError(t, e)
		require.NotEqual(t, digest, changedDigest)
	}
	// A new optional zero field cannot replace a required v1 zero-valued ratio.
	malformed := bytes.Replace(legacy, []byte(`"completion_ratio":3`), []byte(`"input_limit":0`), 1)
	_, err = Decode(malformed)
	require.ErrorIs(t, err, ErrInvalid)
	malformed = bytes.Replace(legacy, []byte(`"completion_ratio":3`), []byte(`"provider_contract_digest":""`), 1)
	_, err = Decode(malformed)
	require.ErrorIs(t, err, ErrInvalid)
	q.InputLimit = 0
	_, _, err = Canonical(q)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestVersionTwoRequiresExplicitBaselineGroupAuthority(t *testing.T) {
	q := fixture()
	q.Version, q.GroupConfigVersion = 2, 0
	q.InputLimit = 4096
	q.ProviderContractDigest = strings.Repeat("a", 64)
	wire, digest, err := Canonical(q)
	require.NoError(t, err)
	require.Contains(t, string(wire), `"group_config_version":0`)
	decoded, err := Decode(wire)
	require.NoError(t, err)
	require.Equal(t, q, decoded)
	for name, replacement := range map[string]string{
		"missing": "", "null": `"group_config_version":null,`,
		"negative": `"group_config_version":-1,`, "string": `"group_config_version":"0",`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode(bytes.Replace(wire, []byte(`"group_config_version":0,`), []byte(replacement), 1))
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
	q.GroupConfigVersion = 1
	_, changedDigest, err := Canonical(q)
	require.NoError(t, err)
	require.NotEqual(t, digest, changedDigest)
	legacy := fixture()
	legacy.GroupConfigVersion = 0
	_, _, err = Canonical(legacy)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestCanonicalJSONBEquivalentRepresentations(t *testing.T) {
	q := fixture()
	canonical, expected, err := Canonical(q)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &fields); err != nil {
		t.Fatal(err)
	}
	// Reverse canonical field order and use equivalent numeric spelling, as a
	// fixture for semantic JSONB readback. This does not claim PG was started.
	keys := []string{"outbound_digest", "output_limit", "group_ratio", "completion_ratio", "model_ratio", "channel_id", "group_config_version", "group", "model", "version"}
	fields["model_ratio"] = json.RawMessage("2.000e+0")
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%q : %s", key, fields[key]))
	}
	reordered := []byte(" {\n" + strings.Join(parts, ",\n") + "\n} ")
	got, digest, err := Canonicalize(reordered)
	if err != nil || digest != expected || !bytes.Equal(got, canonical) {
		t.Fatalf("semantic readback changed commitment: %v", err)
	}
	if !bytes.Contains(canonical, []byte(`"version":1`)) || bytes.Contains(canonical, []byte(`"Version"`)) {
		t.Fatal("canonical JSON cannot satisfy the sealed SQL version predicate")
	}
}

func TestCanonicalBindsEveryField(t *testing.T) {
	_, expected, _ := Canonical(fixture())
	mutations := map[string]func(*Quote){
		"model":          func(q *Quote) { q.Model += "2" },
		"group":          func(q *Quote) { q.Group += "2" },
		"authority":      func(q *Quote) { q.GroupConfigVersion++ },
		"channel":        func(q *Quote) { q.ChannelID++ },
		"input_ratio":    func(q *Quote) { q.ModelRatio++ },
		"output_ratio":   func(q *Quote) { q.CompletionRatio++ },
		"group_ratio":    func(q *Quote) { q.GroupRatio++ },
		"output_limit":   func(q *Quote) { q.OutputLimit++ },
		"outbound_bytes": func(q *Quote) { q.OutboundDigest[0] ^= 1 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			q := fixture()
			mutate(&q)
			_, actual, err := Canonical(q)
			if err != nil || actual == expected {
				t.Fatalf("changed %s did not change commitment: %v", name, err)
			}
		})
	}
}

func TestCanonicalRejectsMalformedSnapshots(t *testing.T) {
	valid, _, _ := Canonical(fixture())
	text := string(valid)
	cases := map[string]string{
		"missing_version":            strings.Replace(text, `"version":1,`, "", 1),
		"missing_zero_allowed_ratio": strings.Replace(text, `"completion_ratio":3,`, "", 1),
		"unknown":                    strings.Replace(text, `"version":1`, `"version":1,"extra":0`, 1),
		"wrong_case":                 strings.Replace(text, `"version":1`, `"Version":1`, 1),
		"duplicate":                  strings.Replace(text, `"version":1`, `"version":1,"version":1`, 1),
		"escaped_duplicate":          strings.Replace(text, `"version":1`, `"version":1,"\u0076ersion":1`, 1),
		"trailing":                   text + `{}`,
		"wrong_version":              strings.Replace(text, `"version":1`, `"version":2`, 1),
		"missing_authority":          strings.Replace(text, `"group_config_version":4,`, "", 1),
		"zero_authority":             strings.Replace(text, `"group_config_version":4`, `"group_config_version":0`, 1),
		"string_ratio":               strings.Replace(text, `"completion_ratio":3`, `"completion_ratio":"3"`, 1),
		"null_zero_allowed_ratio":    strings.Replace(text, `"completion_ratio":3`, `"completion_ratio":null`, 1),
		"infinite_ratio":             strings.Replace(text, `"completion_ratio":3`, `"completion_ratio":1e9999`, 1),
		"fractional_version":         strings.Replace(text, `"version":1`, `"version":1.5`, 1),
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(valid, &fields)
	for name, raw := range map[string]string{"short_digest": `[1]`, "long_digest": `[1` + strings.Repeat(",1", 32) + `]`, "base64_digest": `"AQ=="`, "null_digest_element": `[null` + strings.Repeat(",1", 31) + `]`, "fractional_digest_element": `[0.5` + strings.Repeat(",1", 31) + `]`, "overflow_digest": `[256` + strings.Repeat(",1", 31) + `]`} {
		original := fields["outbound_digest"]
		fields["outbound_digest"] = json.RawMessage(raw)
		encoded, _ := json.Marshal(fields)
		cases[name] = string(encoded)
		fields["outbound_digest"] = original
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Canonicalize([]byte(raw)); err == nil {
				t.Fatal("invalid snapshot accepted")
			}
		})
	}
}

func TestCanonicalFloatPolicy(t *testing.T) {
	q := fixture()
	q.CompletionRatio = 0
	zero, digest, err := Canonical(q)
	if err != nil {
		t.Fatal(err)
	}
	q.CompletionRatio = math.Copysign(0, -1)
	negativeZero, negativeDigest, err := Canonical(q)
	if err != nil || digest != negativeDigest || !bytes.Equal(zero, negativeZero) {
		t.Fatal("negative zero must have the same pricing commitment")
	}
	for _, invalid := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1} {
		q.CompletionRatio = invalid
		if _, _, err := Canonical(q); err == nil {
			t.Fatal("invalid float accepted")
		}
	}
}
