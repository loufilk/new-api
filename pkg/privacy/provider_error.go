package privacy

import (
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// These are public classifications, not arbitrary merchant or channel IDs.
// Keep this separate from the log and plugin allowlists.
func isProviderCategory(name string) bool {
	switch name {
	case "fixed_merchant_unavailable", "fixed_merchant_circuit_open", "invalid_request", "capability_not_supported", "model_not_found":
		return true
	}
	return false
}

var (
	providerRequestID = regexp.MustCompile(`(?i)\(?\b(?:x[-_ ]?)?request[-_ ]?id\s*[:：=]\s*[a-z0-9_.:-]+\)?`)
	providerSecrets   = regexp.MustCompile(`(?i)\b(?:bearer\s+|sk-(?:ant-)?|(?:api[-_ ]?key|token|password|secret|access[-_ ]?key|credential|signature)\s*["']?\s*[:=]\s*["']?)[^\s"',;{}]+`)
	sensitiveHeader   = regexp.MustCompile(`(?i)\b(?:authorization|cookie|proxy-authorization|x-api-key)\s*["']?\s*[:=]`)
	// Operators sometimes receive a prose diagnostic without structured
	// credentials. Do not restore explicitly private sections after sanitizing.
	operatorDetail = regexp.MustCompile(`(?i)\b(?:confidential|sensitive|internal|private|debug)[\s_-]+(?:(?:upstream|gateway|server|provider|merchant|channel|vendor|routing)[\s_-]+)?(?:diagnostics?|details?|traces?|exceptions?|headers?|payloads?|identifiers?|credentials?|dumps?|logs?|data|information|config(?:uration)?)\b|(?:内部|机密|敏感|调试)(?:诊断|信息|详情|数据|配置|日志|堆栈)`)
	// A private marker can follow a provider label or stand alone. Go's
	// word boundary treats the underscore as a word character.
	privateDiagnostic = regexp.MustCompile(`(?i)(?:(?:^|[^a-z0-9])private(?:$|[^a-z0-9])|\b(?:traceback|stack trace|panic:|sqlstate|org-[a-z0-9]|secret\b|internal[-_](?:id|host|key|channel))|\b(?:channel|provider|merchant|account|organization|workspace|upstream|supplier|vendor)[-_ ]?(?:id|name)?\s*[:=#]\s*\S|(?:渠道|供应商|商家|服务商|账户)(?:编号|名称|ID)?\s*[#：:=]\s*\S|\b[\w.+-]+@[\w.-]+\.[a-z]{2,}|https?://[^\s]+|\b[a-z0-9_-]{36,}\b)`)
)

// Replace overlapping display labels and model names in one pass. A longer
// deployment wins over a shorter alias, and a public alias wins over a label
// embedded in it. Credential values are masked independently of this exception.
func maskProviderNames(c *gin.Context, text string) string {
	requested := RequestedModel(c)
	names := []string{
		requested,
		common.GetContextKeyString(c, constant.ContextKeyChannelName),
		common.GetContextKeyString(c, constant.ContextKeyErrorUpstreamModel),
	}
	names = append(names, c.GetStringSlice(string(constant.ContextKeyErrorModelVariants))...)
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, name := range names {
		if name == "" || !strings.Contains(text, name) {
			continue
		}
		replacement := "***"
		if name == requested {
			replacement = requested
		}
		pairs = append(pairs, name, replacement)
	}
	if len(pairs) == 0 {
		return text
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// Preserve actionable provider messages. Never append raw metadata, client
// credentials, the upstream request ID, or gateway-generated diagnostic dumps.
func providerText(c *gin.Context, raw, fallback string) string {
	return projectProviderText(c, raw, fallback, false)
}

func projectProviderText(c *gin.Context, raw, fallback string, nativeClaude bool) string {
	if c == nil || len(raw) > 4096 || UpstreamFundsFailure("", raw) || privateFundsDetail.MatchString(raw) {
		return fallback
	}
	text := strings.TrimSpace(raw)
	if text == "" || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "<") ||
		(strings.HasPrefix(text, "[") && gjson.Valid(text)) || strings.ContainsAny(text, "\x00\r") ||
		sensitiveHeader.MatchString(text) {
		return fallback
	}
	if kitutil.PublicErrorText(text) != text {
		return scopedErrorText(kitutil.NetworkErrorMessage, localRequestID(c))
	}
	text = strings.TrimSpace(providerRequestID.ReplaceAllString(text, ""))
	// Plugin-defined messages are administrative diagnostics. For native
	// providers use the same safe rewrites as the historical log projection,
	// before considering the more permissive protocol-specific text.
	if detail := PublicValidationMessage(text); detail != "" {
		text = detail
	} else if common.GetContextKeyInt(c, constant.ContextKeyChannelType) == constant.ChannelTypeTaskPlugin {
		return fallback
	}
	for _, value := range []string{common.GetContextKeyString(c, constant.ContextKeyChannelKey), c.GetString("token_key")} {
		if value != "" {
			text = strings.ReplaceAll(text, value, "***")
		}
	}
	text = maskProviderNames(c, text)
	// Strip credentials before projecting the message, including provider keys
	// echoed without their usual prefix. Preserve structured parameter paths.
	// A validation path ending in ".signature: Field required" contains
	// a field name, not a signature. Never exempt a supplied value.
	if !strings.Contains(text, ".signature: ") || !isPublicFieldError(text) {
		text = providerSecrets.ReplaceAllString(text, "***")
	}
	text = strings.TrimSpace(kitutil.MaskSensitiveInfo(text, clientErrorUpstreamAddresses(c)...))
	diagnostic := text
	if nativeClaude && strings.Contains(text, "Input tag") {
		// This quoted public discriminator exceeds the opaque credential
		// length threshold. Keep inspecting every other part of the message.
		diagnostic = strings.ReplaceAll(text, "'text_editor_code_execution_tool_result'", "'tool_result'")
	}
	if text == "" || privateDiagnostic.MatchString(diagnostic) || operatorDetail.MatchString(diagnostic) {
		return fallback
	}
	return scopedErrorText(text, localRequestID(c))
}

// Reinsert only the projected message and known categories into the sanitized
// frame. The original envelope is not forwarded. Normal tokens and tools are
// never passed through a JSON round trip.
func restoreProviderFrame(c *gin.Context, raw, clean []byte) []byte {
	if !Restricted(c) || c == nil || !gjson.ValidBytes(raw) {
		return clean
	}
	var nestedUnavailable string
	for _, path := range []string{"error.", "response.error.", ""} {
		if path == "" {
			if !isErrorEventType(gjson.GetBytes(raw, "type").Str) {
				continue
			}
			// The generic scrubber may have kept a standard code or a
			// duplicate message on the envelope. Do not restore a conflicting
			// classification after projecting the nested error.
			if nestedUnavailable != "" {
				if gjson.GetBytes(clean, "code").Type == gjson.String {
					clean, _ = sjson.SetBytes(clean, "code", "server_error")
				}
				if gjson.GetBytes(clean, "message").Type == gjson.String {
					clean, _ = sjson.SetBytes(clean, "message", nestedUnavailable)
				}
				continue
			}
		}
		msg := gjson.GetBytes(raw, path+"message")
		old := gjson.GetBytes(clean, path+"message")
		if msg.Type != gjson.String || old.Type != gjson.String {
			continue
		}
		typ := gjson.GetBytes(raw, path+"type").Str
		code := gjson.GetBytes(raw, path+"code").Str
		if projected, hide := projectProviderFailure(c, msg.Str, typ, code, gjson.GetBytes(raw, "code").Str); hide {
			// Keep flat Responses event names and sequence IDs intact.
			if path != "" {
				clean, _ = sjson.SetBytes(clean, path+"type", projected.Type)
				if projected.Type == "server_error" {
					nestedUnavailable = projected.Message
				}
			}
			clean, _ = sjson.SetBytes(clean, path+"code", projected.Code)
			clean, _ = sjson.SetBytes(clean, path+"message", projected.Message)
			continue
		}
		_, ok := clientSafeErrorTypes[typ]
		// A Responses error can be flat and contain no code. The caller
		// already checked the server-owned explicit-rejection marker.
		flatError := path == "" && isErrorEventType(typ)
		if !flatError && !ok && !isProviderCategory(typ) && !isProviderCategory(code) && !IsSafeErrorCode(code) && typ != "<nil>" {
			continue
		}
		if v, err := sjson.SetBytes(clean, path+"message", providerText(c, msg.Str, old.Str)); err == nil {
			clean = v
		}
		for _, field := range []string{"type", "code"} {
			value := gjson.GetBytes(raw, path+field)
			if value.Type == gjson.String && isProviderCategory(value.Str) {
				if v, err := sjson.SetBytes(clean, path+field, value.Str); err == nil {
					clean = v
				}
			}
		}
	}
	return clean
}
