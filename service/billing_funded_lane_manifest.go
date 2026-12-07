package service

import (
	"bytes"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// strictFundedLaneObject rejects ambiguity before Go's struct decoder can
// accept a case-insensitive alias, a duplicate field or null as a zero value.
// The caller names the complete required field set for this particular object.
func strictFundedLaneObject(raw []byte, required ...string) (map[string]common.RawMessage, error) {
	fields, err := paidLaneJSONFields(raw)
	if err != nil || len(fields) != len(required) {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	for _, key := range required {
		value, present := fields[key]
		if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, model.ErrFundedLaneV1Unavailable
		}
	}
	return fields, nil
}

func strictFundedLaneArray(raw []byte) ([]common.RawMessage, error) {
	value := bytes.TrimSpace(raw)
	if len(value) == 0 || value[0] != '[' {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	var items []common.RawMessage
	if common.DecodeJsonStrict(bytes.NewReader(value), &items) != nil {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	for _, item := range items {
		if bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
			return nil, model.ErrFundedLaneV1Unavailable
		}
	}
	return items, nil
}

// decodeFundedLaneServiceConfig checks the complete unambiguous JSON shape.
// Database/login authority, provider qualification, enrollment and numeric
// policy bounds remain startup checks after this pure parsing boundary.
func decodeFundedLaneServiceConfig(raw string) (fundedLaneServiceConfig, error) {
	var config fundedLaneServiceConfig
	if len(raw) == 0 || len(raw) > 128<<10 {
		return config, model.ErrFundedLaneV1Unavailable
	}
	fields, err := strictFundedLaneObject([]byte(raw), "runtime", "user_ids", "providers", "request_connections", "control_connections", "trace")
	if err != nil {
		return config, err
	}
	runtime, err := strictFundedLaneObject(fields["runtime"], "version", "system_identifier", "database_oid", "login_oid", "owner_oid", "generation", "candidate_sha256", "retired_login_oids")
	if err != nil {
		return config, err
	}
	if _, err := strictFundedLaneArray(runtime["retired_login_oids"]); err != nil {
		return config, err
	}
	if _, err := strictFundedLaneArray(fields["user_ids"]); err != nil {
		return config, err
	}
	providers, err := strictFundedLaneArray(fields["providers"])
	if err != nil {
		return config, err
	}
	for _, provider := range providers {
		if _, err := strictFundedLaneObject(provider, "id", "evidence_sha256", "evidence_reference", "protocol", "channel_id", "origin", "model",
			"credential_sha256", "organization", "billing_policy_version", "max_billed_input_tokens", "max_billed_output_tokens"); err != nil {
			return config, err
		}
	}
	if common.DecodeJsonStrict(bytes.NewBufferString(raw), &config) != nil {
		return fundedLaneServiceConfig{}, model.ErrFundedLaneV1Unavailable
	}
	return config, nil
}

// ServiceFundedLaneRuntimeManifest exposes only the pure shape-checked runtime
// stanza for pre-startup database compatibility checks. Parsing alone confers
// no database, provider, enrollment or financial authority.
func ServiceFundedLaneRuntimeManifest(raw string) (model.FundedLaneRuntimeConfig, error) {
	config, err := decodeFundedLaneServiceConfig(raw)
	return config.Runtime, err
}
