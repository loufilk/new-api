package privacy

import (
	"regexp"
	"strings"
)

// Logs lack the credentials and upstream names used by the live redactor.
// Accept only complete protocol paths, bounded indices and fixed reasons.
var (
	validationPath = regexp.MustCompile(`^(?:` +
		`messages|messages\.[0-9]{1,6}\.(?:role|content)|` +
		`messages\.[0-9]{1,6}\.content\.[0-9]{1,6}` +
		`(?:\.(?:type|text|thinking|signature|thinking\.signature|web_fetch_tool_result\.content|tool_use_id|input|` +
		`image\.source\.base64(?:\.media_type)?|document\.source\.base64\.media_type))?|` +
		`system(?:\.[0-9]{1,6}\.(?:type|text))?|tools(?:\.[0-9]{1,6}(?:\.custom)?(?:\.input_schema|\.name)?)?|` +
		`metadata\.(?:session_id|user_id)|thinking\.(?:type|budget_tokens|adaptive\.display)|output_config\.(?:format|effort)|` +
		`model|max_tokens|temperature|top_p|tool_choice)$`)
	contextLength     = regexp.MustCompile(`^prompt is too long: [0-9]{1,9} tokens > [0-9]{1,9} maximum$`)
	unionLimit        = regexp.MustCompile(`^Schemas contains too many parameters with union types \([0-9]{1,6} parameters with type arrays or anyOf\)\. This causes exponential compilation cost\. Reduce the number of nullable or union-typed parameters \(limit: [0-9]{1,6} parameters with unions\)\.$`)
	imageTypeMismatch = regexp.MustCompile(`^The image was specified using the image/(?:png|jpeg|gif|webp) media type, but the image appears to be an? image/(?:png|jpeg|gif|webp)(?: image)?$`)
)

const (
	invalidThinkingSignature = "Invalid `signature` in `thinking` block"
	modifiedThinkingHistory  = "`thinking` or `redacted_thinking` blocks in the latest assistant message cannot be modified. These blocks must remain as they were in the original response."
)

// ThinkingHistoryError identifies actionable errors only on the documented
// message paths. It never consumes or exposes a submitted signature value.
func ThinkingHistoryError(message string) bool {
	if len(message) > 512 || !strings.HasPrefix(message, "messages.") {
		return false
	}
	path, reason, found := strings.Cut(message, ": ")
	if !found || !validationPath.MatchString(path) {
		return false
	}
	switch reason {
	case invalidThinkingSignature, modifiedThinkingHistory:
		return true
	case "Field required":
		return strings.HasSuffix(path, ".signature")
	}
	return false
}

func isPublicFieldError(message string) bool {
	path, reason, ok := strings.Cut(message, ": ")
	if !ok || !validationPath.MatchString(path) {
		return false
	}
	switch reason {
	case "Field required", "Extra inputs are not permitted", "Input should be an object",
		"Input should be a valid string", "Input should be a valid integer", "Input should be a valid list",
		"Input should be 'text'", "Input should be 'summarized', 'omitted'", "Input does not match the expected shape.",
		"Input should be 'image/jpeg', 'image/png', 'image/gif' or 'image/webp'", "Input should be 'application/pdf'",
		invalidThinkingSignature,
		modifiedThinkingHistory,
		"input_schema does not support oneOf, allOf, or anyOf at the top level":
		return true
	}
	return strings.HasSuffix(path, ".image.source.base64") && imageTypeMismatch.MatchString(reason)
}

// PublicValidationMessage returns an empty string for unrecognized diagnostics.
// Never copy a model name, schema property, input value or arbitrary suffix
// from a stored error into a user-facing log.
func PublicValidationMessage(message string) string {
	if len(message) > 512 {
		return ""
	}
	if isPublicFieldError(message) || contextLength.MatchString(message) || unionLimit.MatchString(message) {
		return message
	}
	switch message {
	case "Could not process image",
		`"thinking.type.disabled" is not supported for this model. Use "thinking.type.adaptive" and "output_config.effort" to control thinking behavior.`,
		`"thinking.type.enabled" is not supported for this model. Use "thinking.type.adaptive" and "output_config.effort" to control thinking behavior.`:
		return message
	}
	if strings.HasSuffix(message, " requires adaptive thinking or thinking.type=between_tools; omit thinking or use one of those modes") {
		return "This model requires adaptive thinking or thinking.type=between_tools. Omit thinking or use one of those modes."
	}
	if strings.HasSuffix(message, " requires adaptive thinking; omit thinking or use thinking.type=adaptive and output_config.effort") {
		return "This model requires adaptive thinking. Omit thinking or use thinking.type=adaptive and output_config.effort."
	}
	if path, reason, ok := strings.Cut(message, ": property 'nullable' at "); ok &&
		strings.HasSuffix(path, ".custom") && validationPath.MatchString(path) &&
		strings.Contains(reason, "is not supported, because it is not a JSON Schema keyword.") {
		return path + `: 'nullable' is not supported. To allow null, add "null" to 'type'.`
	}
	return ""
}
