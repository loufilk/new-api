package model

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/privacy"
)

const (
	logOtherAdminInfoKey    = "admin_info"
	logOtherRootInfoKey     = "root_info"
	logOtherAuditInfoKey    = "audit_info"
	logOtherContentPartsKey = "content_parts"
)

// legacySensitiveLogOtherKeys are historical top-level fields that must never
// be written via SetPublic and must be stripped from user-visible projections.
var legacySensitiveLogOtherKeys = []string{
	"channel_id",
	"channel_name",
	"channel_type",
}

// These legacy diagnostics are promoted to admin_info when administrators read
// old records, without rewriting the stored log or overriding scoped values.
var legacyAdminLogOtherKeys = []string{
	"reject_reason",
	"upstream_model_name",
	"po",
	"request_conversion",
	"response_model",
	"billing_model",
	"conversion_diagnostics",
	"conversion_diagnostics_truncated",
	"request_policy",
	"stream_diagnostics",
	"stream_status",
}

type logOtherVisibility int

const (
	logOtherVisibilityUser logOtherVisibility = iota
	logOtherVisibilityAdmin
	logOtherVisibilityRoot
)

// LogOther separates usage-log metadata by the audience allowed to see it.
// Its maps stay private so callers cannot accidentally place privileged fields
// in the user-visible top level.
type LogOther struct {
	public    map[string]any
	adminInfo map[string]any
	rootInfo  map[string]any
	auditInfo map[string]any
}

func NewLogOther() *LogOther {
	return &LogOther{}
}

func isReservedLogOtherKey(key string) bool {
	switch key {
	case logOtherAdminInfoKey, logOtherRootInfoKey, logOtherAuditInfoKey:
		return true
	default:
		return slices.Contains(legacySensitiveLogOtherKeys, key) || slices.Contains(legacyAdminLogOtherKeys, key)
	}
}

// SetPublic records metadata that log owners may receive from self/token log APIs.
// It rejects role-scoped and legacy-sensitive keys so new writers cannot recreate
// the historical channel/reject-reason leak.
func (o *LogOther) SetPublic(key string, value any) bool {
	return o != nil && !isReservedLogOtherKey(key) && setLogField(&o.public, key, value)
}

func setLogField(fields *map[string]any, key string, value any) bool {
	if key == "" {
		return false
	}
	if *fields == nil {
		*fields = make(map[string]any)
	}
	(*fields)[key] = value
	return true
}

func (o *LogOther) MergePublic(values map[string]any) {
	for key, value := range values {
		o.SetPublic(key, value)
	}
}

// setContent stores structured content under content_parts, which the web
// console renders in the viewer's language, and returns the English text kept
// in the content column for exports and API callers.
func (o *LogOther) setContent(parts []*common.Message) string {
	if len(parts) == 0 {
		return ""
	}
	o.SetPublic(logOtherContentPartsKey, parts)
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		texts = append(texts, part.Error())
	}
	return strings.Join(texts, ", ")
}

func (o *LogOther) SetAdmin(key string, value any) bool {
	return o != nil && setLogField(&o.adminInfo, key, value)
}

func (o *LogOther) MergeAdmin(values map[string]any) {
	for key, value := range values {
		o.SetAdmin(key, value)
	}
}

func (o *LogOther) SetRoot(key string, value any) bool {
	return o != nil && setLogField(&o.rootInfo, key, value)
}

func (o *LogOther) MergeRoot(values map[string]any) {
	for key, value := range values {
		o.SetRoot(key, value)
	}
}

func (o *LogOther) SetAudit(key string, value any) bool {
	return o != nil && setLogField(&o.auditInfo, key, value)
}

func (o *LogOther) MergeAudit(values map[string]any) {
	for key, value := range values {
		o.SetAudit(key, value)
	}
}

func (o *LogOther) toMap() map[string]any {
	result := make(map[string]any)
	if o == nil {
		return result
	}

	maps.Copy(result, o.public)
	if len(o.adminInfo) > 0 {
		result[logOtherAdminInfoKey] = maps.Clone(o.adminInfo)
	}
	if len(o.auditInfo) > 0 {
		result[logOtherAuditInfoKey] = maps.Clone(o.auditInfo)
	}
	if len(o.rootInfo) > 0 {
		result[logOtherRootInfoKey] = maps.Clone(o.rootInfo)
	}
	return result
}

// JSONString returns the complete stored representation, including all
// privileged scopes. API projections must use the role-specific formatter.
func (o *LogOther) JSONString() string {
	if o == nil {
		return ""
	}
	data, err := common.Marshal(o.toMap())
	if err != nil {
		common.SysError(common.LogText("failed to marshal log other: %s", err.Error()))
		return ""
	}
	return string(data)
}

// Snapshot returns a detached top-level view for tests and read-only
// inspection. Mutating it cannot add or replace fields in LogOther.
func (o *LogOther) Snapshot() map[string]any {
	if o == nil {
		return nil
	}
	return o.toMap()
}

func (o *LogOther) MarshalJSON() ([]byte, error) {
	return common.Marshal(o.toMap())
}

func normalizeLegacyAdminInfo(values map[string]json.RawMessage) bool {
	var adminInfo map[string]json.RawMessage
	for _, key := range legacyAdminLogOtherKeys {
		value, exists := values[key]
		if !exists {
			continue
		}
		if adminInfo == nil {
			if raw, exists := values[logOtherAdminInfoKey]; exists {
				_ = common.Unmarshal(raw, &adminInfo)
			}
			if adminInfo == nil {
				adminInfo = make(map[string]json.RawMessage)
			}
		}
		if _, scoped := adminInfo[key]; !scoped {
			adminInfo[key] = value
		}
	}
	if adminInfo == nil {
		return false
	}
	encodedAdminInfo, err := common.Marshal(adminInfo)
	if err != nil {
		return false
	}
	values[logOtherAdminInfoKey] = encodedAdminInfo
	for _, key := range legacyAdminLogOtherKeys {
		delete(values, key)
	}
	return true
}

// formatLogOtherJSON applies the role projection while keeping untouched JSON
// values as RawMessage. This preserves integers larger than JavaScript's safe
// range instead of round-tripping them through float64.
func formatLogOtherJSON(value string, visibility logOtherVisibility) string {
	if value == "" {
		return ""
	}

	var values map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(value, &values); err != nil {
		if visibility == logOtherVisibilityRoot {
			return value
		}
		return "{}"
	}

	size := len(values)
	normalized := false
	if visibility == logOtherVisibilityUser {
		delete(values, logOtherAdminInfoKey)
		delete(values, logOtherRootInfoKey)
		delete(values, logOtherAuditInfoKey)
		for _, key := range legacySensitiveLogOtherKeys {
			delete(values, key)
		}
		for _, key := range legacyAdminLogOtherKeys {
			delete(values, key)
		}
		if raw, exists := values["error_code"]; exists {
			var code string
			if common.Unmarshal(raw, &code) != nil || !privacy.IsSafeErrorCode(code) {
				delete(values, "error_code")
			}
		}
	} else {
		normalized = normalizeLegacyAdminInfo(values)
		if visibility == logOtherVisibilityAdmin {
			delete(values, logOtherRootInfoKey)
		}
	}
	if !normalized && size == len(values) {
		return value
	}
	formatted, err := common.Marshal(values)
	if err != nil {
		if visibility == logOtherVisibilityRoot {
			return value
		}
		return "{}"
	}
	return string(formatted)
}
