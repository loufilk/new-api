package privacy

import (
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// Failure describes an existing log record or relay failure before removal
// of private diagnostics. Only Kind is suitable for the customer response.
type Failure struct {
	Kind                     string
	UpstreamBalanceExhausted bool
}

var (
	providerFunds      = regexp.MustCompile(`(?i)用户额度不足|(?:可用|账户|账号|剩余|当前)?余额(?:不足|耗尽|已用完)|(?:remaining|current|available)[ _-]+(?:balance|credits?|quota)\s*[:=]|(?:insufficient|exhausted)[ _-]+(?:balance|credits?|funds)|credit balance is too low|billing_hard_limit_reached|balance[ _-]+(?:is[ _-]+)?(?:insufficient|exhausted|depleted)`)
	privateFundsDetail = regexp.MustCompile(`(?i)(?:余额|剩余(?:配额|额度|金额)|预扣(?:费|额度)|(?:account |remaining |current )?(?:balance|credits?|quota))\s*(?::|：|=|为|是|is)?\s*[-+$¥￥0-9]`)
)

// ProviderFundingRefusal is intentionally narrower than redaction. Arbitrary
// field names and a client's text echoed by a validation error are not proof
// that the serving account is out of credit.
func ProviderFundingRefusal(code string, status int, message string) bool {
	if status < 400 || status > 599 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "rate_limit_error", "rate_limit_exceeded", "too_many_requests", "context_length_exceeded", "content_filter", "prompt_blocked":
		return false
	}
	if UpstreamFundsFailure(code, "") {
		return true
	}
	if status != 400 && status != 402 && status != 403 {
		return false
	}
	text := strings.TrimSpace(message)
	if strings.HasPrefix(text, "status_code=") {
		_, text, _ = strings.Cut(text, ", ")
	}
	text = strings.ToLower(text)
	for _, start := range []string{"用户额度不足", "账户余额不足", "余额不足", "账号余额不足", "your credit balance is too low", "your credit balance is exhausted", "credit balance depleted", "insufficient balance", "insufficient funds", "insufficient credits"} {
		if strings.HasPrefix(text, start) {
			return true
		}
	}
	return false
}

func UpstreamFundsFailure(code, message string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "insufficient_user_quota", "insufficient_quota", "billing_hard_limit_reached", "insufficient_balance", "credit_balance_too_low", "balance_exhausted", "insufficient_funds", "token_quota_exhausted":
		return true
	}
	return providerFunds.MatchString(message) || a6Billing.MatchString(message)
}

// Only use this projection on an explicitly parsed provider response. Local
// wallet rejections retain the gateway's own documented quota contract.
func projectProviderFailure(c *gin.Context, text string, labels ...string) (types.OpenAIError, bool) {
	if Restricted(c) {
		hide := UpstreamFundsFailure("", text) || privateFundsDetail.MatchString(text)
		for _, label := range labels {
			hide = hide || UpstreamFundsFailure(label, "")
		}
		if hide {
			return types.OpenAIError{Type: "server_error", Code: "server_error", Message: scopedErrorText(a6Unavailable, localRequestID(c))}, true
		}
	}
	return a6Projection(c, text, labels...)
}

func ClassifyFailure(source, code string, status int, message string) Failure {
	code = strings.ToLower(strings.TrimSpace(code))
	upstream := source == "upstream" || source == "channel" || source == "transport"
	if upstream && ProviderFundingRefusal(code, status, message) {
		return Failure{Kind: "upstream", UpstreamBalanceExhausted: true}
	}
	return Failure{Kind: failureKind(upstream, code, status, strings.ToLower(message))}
}

func failureKind(upstream bool, code string, status int, message string) string {
	switch code {
	case "client_gone", "client_disconnected", "client_cancelled", "canceled", "cancelled", "context_canceled":
		return "canceled"
	case "task_timeout", "timeout", "timeout_error", "request_timeout", "deadline_exceeded", "channel:response_time_exceeded":
		return "timeout"
	case "string_above_max_length", "request_too_large", "context_length_exceeded", "context_window_exceeded", "prompt_too_long", "max_context_length_exceeded", "input_too_long":
		return "context"
	case "content_filter", "content_policy_violation", "sensitive_words_detected", "prompt_blocked", "safety", "moderation_blocked", "response_rejected":
		return "content"
	case "billing_account_admission_limit", "rate_limit_exceeded", "rate_limit_error", "too_many_requests", "rate_limited", "rpm_limit_exceeded", "tpm_limit_exceeded":
		return "rate_limit"
	case "unsupported_model", "model_not_found", "model_not_available", "no_available_channel", "get_channel_failed", "model_price_error":
		return "model"
	}
	if !upstream {
		switch code {
		case "insufficient_user_quota", "insufficient_quota", "insufficient_balance", "user_quota_exhausted":
			return "balance"
		case "pre_consume_token_quota_failed", "token_quota_exhausted", "token_quota_insufficient", "insufficient_token_quota", "daily_quota_exceeded":
			return "key_quota"
		case "invalid_api_key", "invalid_token", "token_expired", "token_disabled", "api_key_expired", "authentication_error", "token_not_found", "token_invalid":
			return "key"
		case "access_denied", "token_model_restricted", "ip_not_allowed", "model_not_allowed", "token_ip_restricted", "model_access_denied":
			return "key_restricted"
		}
	} else {
		switch code {
		case "invalid_api_key", "invalid_authentication", "authentication_error", "api_key_expired", "permission_error", "api_key_invalid":
			return "upstream"
		}
	}
	switch {
	case status == 499 || strings.Contains(message, "context canceled"):
		return "canceled"
	case status == 408 || status == 524 || status == 504 || strings.Contains(message, "deadline exceeded") || strings.Contains(message, "timed out") || strings.Contains(message, "i/o timeout"):
		return "timeout"
	case status == 429:
		return "rate_limit"
	case strings.HasPrefix(code, "violation_fee.") || strings.Contains(message, "content policy") || strings.Contains(message, "content_filter") || strings.Contains(message, "内容审核"):
		return "content"
	case strings.Contains(message, "context length") || strings.Contains(message, "context window") || strings.Contains(message, "prompt is too long") || strings.Contains(message, "too many input tokens") || strings.Contains(message, "上下文长度"):
		return "context"
	case status == 400 || status == 422 || status == 413 || status == 415 || code == "invalid_request" || code == "invalid_request_error" || code == "bad_request_body" || code == "convert_request_failed":
		return "request"
	case upstream || status >= 500:
		return "upstream"
	case status == 401:
		return "key"
	case status == 403:
		return "key_restricted"
	case status == 404:
		return "model"
	}
	return "other"
}
