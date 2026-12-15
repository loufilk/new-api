package privacy

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// An absolute custom route may target a different provider from the channel's
// default. Use the origin recorded at dispatch; only fall back to the base URL
// when the transport did not record one. Never consult client-supplied headers.
func a6Channel(c *gin.Context) bool {
	if c == nil || !Restricted(c) {
		return false
	}
	address := strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyUpstreamRequestOrigin))
	if address == "" {
		address = strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl))
	}
	if address == "" {
		return false
	}
	if !strings.Contains(address, "://") && !strings.HasPrefix(address, "//") {
		address = "//" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	hostname := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, domain := range []string{"a6api.vip", "a6api.com", "a6api.cc"} {
		if hostname == domain || strings.HasSuffix(hostname, "."+domain) {
			return true
		}
	}
	return false
}

const a6Unavailable = "Service temporarily unavailable. Please try again later."

var (
	a6Internal       = regexp.MustCompile(`(?i)商家|商户|供应商|供货商|服务商|熔断|智能路由|固定渠道|渠道故障|无可用渠道|上游(?:凭证|账户|账号|余额|额度|令牌)|服务暂时不可用|a6api|fixed[_ -]merchant|merchant[_ -](?:is[_ -])?(?:unavailable|disabled|fault|error|circuit|balance|quota)|(?:provider|supplier|vendor)[_ -](?:is[_ -])?(?:unavailable|disabled|fault|error|circuit)|circuit[_ -](?:open|breaker)`)
	a6Billing        = regexp.MustCompile(`(?i)余额(?:不足|耗尽|已用完)|额度(?:不足|耗尽|已用完|上限)|配额(?:不足|耗尽|已用完)|(?:insufficient|exhausted)[_ -](?:funds|balance|quota|credits)|\bcredit[_ -]balance[_ -](?:is[_ -])?(?:too[_ -]low|insufficient|exhausted|depleted)\b|(?:token[_ -])?quota[_ -](?:is[_ -])?(?:exhausted|depleted|exceeded)|billing_hard_limit_reached`)
	a6VendorPrefix   = regexp.MustCompile(`(?i)^(?:[\w*-]+\.)?(?:modelarts|inferhub)\.(?:[0-9]+\.)*[0-9]+\s*[:：]\s*`)
	a6Detail         = regexp.MustCompile(`(?i)(?:上游说明|上游错误|upstream (?:message|error))\s*[:：]\s*`)
	a6RequestProblem = regexp.MustCompile(`(?i)\b(?:tool(?:s|_choice|_use|_call|_result)?|temperature|top_p|max_tokens|messages?|parameter|thinking|signature|input|image|pdf|url|range of|param|content type|context length|schema|response_format|json)\b|参数|工具|字段|上下文|图片|文件格式`)
)

// Only changes what is sent to the caller. The original error and HTTP status
// remain available for logging, retry, settlement and the admin channel probe.
func a6Projection(c *gin.Context, text string, labels ...string) (types.OpenAIError, bool) {
	if !a6Channel(c) {
		return types.OpenAIError{}, false
	}
	hidden := a6Internal.MatchString(text)
	billing := a6Billing.MatchString(text)
	capability, invalid := false, false
	for _, label := range labels {
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "capability_not_supported":
			capability = true
		case "invalid_request", "invalid_request_error":
			invalid = true
		case "insufficient_quota", "token_quota_exhausted":
			billing = true
		case "billing_error", "raccoon_upstream":
			hidden = true
		default:
			hidden = hidden || a6Internal.MatchString(label)
			billing = billing || a6Billing.MatchString(label)
		}
	}
	if !billing && !hidden && !capability && !invalid {
		return types.OpenAIError{}, false
	}
	detail := text
	if loc := a6Detail.FindStringIndex(text); loc != nil {
		// A6 often prefixes the useful parameter error with routing advice.
		detail = strings.TrimSpace(text[loc[1]:])
	} else if !billing && !hidden {
		return types.OpenAIError{}, false
	}
	fallback := scopedErrorText(a6Unavailable, localRequestID(c))
	if strings.HasPrefix(detail, "{") {
		// A6 truncates the tail of embedded JSON. Keep only a complete quoted
		// message, never request IDs, retry policy or a partial string.
		field := gjson.Get(detail, "msg")
		if !field.Exists() {
			field = gjson.Get(detail, "message")
		}
		detail = ""
		if field.Type == gjson.String && gjson.Valid(field.Raw) {
			detail = field.Str
		}
	}
	// A definite funding failure is not a model capability or a bad input,
	// even when the upstream wrapper uses one of those classifications.
	if billing || a6Billing.MatchString(detail) {
		return types.OpenAIError{Type: "server_error", Code: "server_error", Message: fallback}, true
	}
	detail = a6VendorPrefix.ReplaceAllString(detail, "")
	if detail != "" && !a6Internal.MatchString(detail) && (a6RequestProblem.MatchString(detail) || (invalid && !hidden)) {
		if message := providerText(c, detail, fallback); message != fallback {
			code := "invalid_request_error"
			if capability {
				code = "capability_not_supported"
			} else if invalid {
				code = "invalid_request"
			}
			return types.OpenAIError{Type: "invalid_request_error", Code: code, Message: message}, true
		}
	}
	if capability {
		return types.OpenAIError{Type: "invalid_request_error", Code: "capability_not_supported", Message: scopedErrorText("This model does not support the requested capability.", localRequestID(c))}, true
	}
	if invalid && !hidden {
		return types.OpenAIError{Type: "invalid_request_error", Code: "invalid_request", Message: scopedErrorText("Invalid request. Please check the request parameters.", localRequestID(c))}, true
	}
	return types.OpenAIError{Type: "server_error", Code: "server_error", Message: fallback}, true
}
