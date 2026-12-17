package model

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
)

// Validate the maps not owned by the ratio registry before publishing any
// sibling. The caller holds the group runtime write guard on both reload paths.
// Preserve the separate write-only conflict checks on legacy visibility rules.
func validateGroupRuntimeValues(values map[string]string) error {
	for key, raw := range values {
		if err := validateGroupField(key, raw); err != nil {
			return fmt.Errorf("invalid %s: %w", key, err)
		}
	}
	return nil
}

func validateGroupField(key, raw string) error {
	switch key {
	case "TopupGroupRatio":
		_, err := common.ParseTopupGroupRatio(raw)
		return err
	case "UserUsableGroups":
		var values map[string]*string
		if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil {
			return errors.New("usable groups must be a JSON object")
		}
		for _, value := range values {
			if value == nil {
				return errors.New("usable group descriptions must be strings")
			}
		}
	case "AutoGroups":
		var values []*string
		if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil {
			return errors.New("automatic groups must be a JSON array")
		}
		for _, value := range values {
			if value == nil {
				return errors.New("automatic groups must be strings")
			}
		}
	case "ModelRequestRateLimitGroup":
		var values map[string][]*int
		if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil {
			return errors.New("group rate limits must be a JSON object")
		}
		for _, pair := range values {
			if len(pair) != 2 || pair[0] == nil || pair[1] == nil {
				return errors.New("group rate limits require two integers")
			}
		}
		return setting.CheckModelRequestRateLimitGroup(raw)
	case "MaxTokenAutoGroups":
		return setting.ValidateMaxTokenAutoGroups(raw)
	}
	return nil
}
