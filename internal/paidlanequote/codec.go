// Package paidlanequote defines the immutable v1 quote wire format used by
// sealed lane experiments. It has no database, price-config or relay imports.
// This codec alone does not certify that a reserve covers the full input cost.
package paidlanequote

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
)

var ErrInvalid = errors.New("invalid sealed paid-lane v1 quote")

// Quote stores the original plain-text pricing policy, not current settings.
// JSON field spelling and order are part of the v1 canonical commitment.
// OutboundDigest is separately computed from the exact final outbound bytes.
// GroupConfigVersion binds admission authority; a later authority version is
// NOT grounds to reject settlement of an already-dispatched original owner.
var providerContractDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Quote struct {
	Version                int               `json:"version"`
	Model                  string            `json:"model"`
	Group                  string            `json:"group"`
	GroupConfigVersion     int64             `json:"group_config_version"`
	ChannelID              int               `json:"channel_id"`
	ModelRatio             float64           `json:"model_ratio"`
	CompletionRatio        float64           `json:"completion_ratio"`
	GroupRatio             float64           `json:"group_ratio"`
	OutputLimit            int               `json:"output_limit"`
	InputLimit             int               `json:"input_limit,omitempty"`
	ProviderContractDigest string            `json:"provider_contract_digest,omitempty"`
	OutboundDigest         [sha256.Size]byte `json:"outbound_digest"`
}

func (q Quote) valid() bool {
	if (q.Version != 1 && q.Version != 2) || q.Model == "" || q.Group == "" || q.GroupConfigVersion < 0 || q.Version == 1 && q.GroupConfigVersion == 0 || q.ChannelID <= 0 ||
		q.OutputLimit <= 0 || q.OutputLimit > math.MaxInt32 || q.OutboundDigest == [sha256.Size]byte{} {
		return false
	}
	if q.Version == 1 && (q.InputLimit != 0 || q.ProviderContractDigest != "") || q.Version == 2 && (q.InputLimit < 1 || q.InputLimit > math.MaxInt32 || !providerContractDigest.MatchString(q.ProviderContractDigest)) {
		return false
	}
	for _, value := range []float64{q.ModelRatio, q.GroupRatio} {
		if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return q.CompletionRatio >= 0 && !math.IsNaN(q.CompletionRatio) && !math.IsInf(q.CompletionRatio, 0)
}

// Canonical commits to validated typed fields, never raw PostgreSQL JSONB
// output. Floats intentionally retain the existing float64 pricing policy;
// their shortest round-trippable JSON spelling is normalized (including -0).
// No money is recalculated here and no raw text, Key or credential is stored.
func Canonical(q Quote) ([]byte, [sha256.Size]byte, error) {
	if !q.valid() {
		return nil, [sha256.Size]byte{}, ErrInvalid
	}
	if q.CompletionRatio == 0 {
		q.CompletionRatio = 0 // canonicalize the sign bit of IEEE-754 negative zero
	}
	encoded, err := json.Marshal(q)
	if err != nil {
		return nil, [sha256.Size]byte{}, ErrInvalid
	}
	return encoded, sha256.Sum256(encoded), nil
}

// Decode requires every v1 field exactly once with its exact case and type.
// Unlike permissive struct decoding, missing/null/unknown/duplicate fields and
// oversized/short digest arrays cannot silently become a valid zero value.
// This is the protocol codec boundary, hence direct encoding/json usage here.
func Decode(raw []byte) (Quote, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return Quote{}, ErrInvalid
	}
	fields := make(map[string]json.RawMessage, 10)
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return Quote{}, ErrInvalid
		}
		switch name {
		case "version", "model", "group", "group_config_version", "channel_id", "model_ratio", "completion_ratio", "group_ratio", "output_limit", "outbound_digest", "input_limit", "provider_contract_digest":
		default:
			return Quote{}, ErrInvalid
		}
		if _, duplicate := fields[name]; duplicate {
			return Quote{}, ErrInvalid
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return Quote{}, ErrInvalid
		}
		fields[name] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || (len(fields) != 10 && len(fields) != 12) {
		return Quote{}, ErrInvalid
	}
	if _, err := decoder.Token(); err != io.EOF {
		return Quote{}, ErrInvalid
	}
	var digest []json.RawMessage
	// A fixed byte array silently pads/truncates, and []byte accepts base64.
	// Decode elements explicitly so null cannot silently become a zero byte.
	if first := bytes.TrimSpace(fields["outbound_digest"]); len(first) == 0 || first[0] != '[' {
		return Quote{}, ErrInvalid
	}
	if json.Unmarshal(fields["outbound_digest"], &digest) != nil || len(digest) != sha256.Size {
		return Quote{}, ErrInvalid
	}
	for _, element := range digest {
		var value byte
		if bytes.Equal(bytes.TrimSpace(element), []byte("null")) || json.Unmarshal(element, &value) != nil {
			return Quote{}, ErrInvalid
		}
	}
	var q Quote
	if json.Unmarshal(raw, &q) != nil || !q.valid() || (q.Version == 1 && len(fields) != 10) || (q.Version == 2 && len(fields) != 12) {
		return Quote{}, ErrInvalid
	}
	if q.Version == 1 {
		if _, present := fields["input_limit"]; present {
			return Quote{}, ErrInvalid
		}
		if _, present := fields["provider_contract_digest"]; present {
			return Quote{}, ErrInvalid
		}
	}
	if q.CompletionRatio == 0 {
		q.CompletionRatio = 0
	}
	return q, nil
}

// Canonicalize is used before writing and after reading JSONB; semantic JSONB
// whitespace/key-order changes preserve the digest while every quote field is
// still bound. Legacy/malformed snapshots must not be silently re-signed.
// Validate raw input BEFORE any JSONB insert; JSONB itself discards duplicate
// keys, so checking only the readback cannot prove a safe original write.
func Canonicalize(raw []byte) ([]byte, [sha256.Size]byte, error) {
	q, err := Decode(raw)
	if err != nil {
		return nil, [sha256.Size]byte{}, err
	}
	return Canonical(q)
}
