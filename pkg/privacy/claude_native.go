package privacy

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// ClaudeNativeEnabled is evaluated against the current attempt, only from
// Claude Messages handlers. Other formats on the same channel stay unchanged.
func ClaudeNativeEnabled(c *gin.Context) bool {
	if c == nil || !Restricted(c) {
		return false
	}
	switch common.GetContextKeyInt(c, constant.ContextKeyChannelType) {
	case constant.ChannelTypeAnthropic, constant.ChannelTypeSub2API, constant.ChannelTypeNewAPI:
		setting, ok := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
		return ok && setting.ClaudeNativePassthrough
	}
	return false
}

// ClaudeErrorEnvelope projects the final error only. A previously committed
// event stream can use the same body, but cannot change its status or headers.
func ClaudeErrorEnvelope(c *gin.Context, apiErr *types.NewAPIError) (int, gin.H) {
	if !ClaudeNativeEnabled(c) {
		return apiErr.StatusCode, gin.H{"type": "error", "error": ClientClaudeError(c, apiErr)}
	}
	view := *apiErr
	body := gin.H{"type": "error"}
	if upstream := apiErr.ClaudeHTTP; upstream != nil {
		view.StatusCode = upstream.Status
		id := upstream.RequestID
		if id != "" && id != localRequestID(c) && id != common.GetContextKeyString(c, constant.ContextKeyChannelKey) && id != c.GetString("token_key") {
			body["request_id"] = id
		}
	}
	safe := clientClaudeError(c, &view, true)
	if id := localRequestID(c); id != "" {
		safe.Message = strings.TrimSuffix(safe.Message, common.MessageWithRequestId("", id))
	}
	switch safe.Type {
	case "invalid_request_error", "authentication_error", "permission_error", "not_found_error",
		"request_too_large", "rate_limit_error", "api_error", "overloaded_error", "billing_error", "timeout_error":
	default:
		switch view.StatusCode {
		case http.StatusUnauthorized:
			safe.Type = "authentication_error"
		case http.StatusForbidden:
			safe.Type = "permission_error"
		case http.StatusNotFound:
			safe.Type = "not_found_error"
		case http.StatusRequestEntityTooLarge:
			safe.Type = "request_too_large"
		case http.StatusTooManyRequests:
			safe.Type = "rate_limit_error"
		case 529:
			safe.Type = "overloaded_error"
		default:
			safe.Type = "api_error"
			if view.StatusCode >= 400 && view.StatusCode < 500 {
				safe.Type = "invalid_request_error"
			}
		}
	}
	// Validation happens before a provider is called. Give the caller a
	// useful field name without exposing Go types or copying input values.
	if IsNativeGatewayClientError(apiErr) && apiErr.GetErrorCode() == types.ErrorCodeInvalidRequest {
		switch {
		case safe.Message == "field messages is required":
			safe.Message = "messages: At least one message is required"
		case strings.Contains(safe.Message, "cannot unmarshal"):
			field := "request"
			for _, name := range []string{"max_tokens", "stop_sequences", "temperature", "top_k", "top_p", "messages", "stream", "metadata", "tools", "thinking"} {
				if strings.Contains(safe.Message, "."+name+" ") || strings.Contains(safe.Message, "."+name+".") {
					field = name
					break
				}
			}
			safe.Message = field + ": Invalid value or type"
		}
	}
	body["error"] = safe
	return view.StatusCode, body
}
