package helper_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeNativeErrorProjection(t *testing.T) {
	const missingSignature = "messages.1.content.0.thinking.signature: Field required"
	const tag = "messages.0.content.0: Input tag 'foo' does not match 'text_editor_code_execution_tool_result'"
	const id = "req_0123456789abcdefghijklmn"
	for _, tc := range []struct {
		name, typ, msg, bodyID, headerID, wantID, wantMessage string
		status                                                int
	}{
		{"preserve enum", "invalid_request_error", tag, id, "", id, tag, 400},
		{"missing thinking signature", "invalid_request_error", missingSignature, id, id, id, missingSignature, 400},
		{"signature value", "invalid_request_error", "messages.1.content.0.thinking.signature: private-value", id, "", id, "messages.1.content.0.thinking.***", 400},
		{"signature plus header", "invalid_request_error", missingSignature + " Authorization: Bearer example", "", "", "", "invalid request", 400},
		{"header only", "rate_limit_error", "slow down", "", id, id, "slow down", 429},
		{"missing id", "api_error", "try later", "", "", "", "try later", 500},
		{"overload", "overloaded_error", "busy", id, id, id, "busy", 529},
		{"conflicting id", "invalid_request_error", "bad format", id, id + "x", "", "bad format", 400},
		{"sensitive header", "invalid_request_error", tag + " x-api-key: private", "merchant-1", "", "", "invalid request", 400},
		{"opaque value", "invalid_request_error", tag + " " + strings.Repeat("x", 40), "req_bad\nvalue", "", "", "invalid request", 400},
		{"credentials", "invalid_request_error", "bad fixture-key", "", "", "", "bad ***", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			c.Set(common.RequestIdKey, "local-01")
			common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture-key")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeSub2API)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{ClaudeNativePassthrough: true})
			raw, err := common.Marshal(gin.H{"type": "error", "request_id": tc.bodyID, "error": gin.H{"type": tc.typ, "message": tc.msg, "private": "hidden"}})
			require.NoError(t, err)
			resp := &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}
			if tc.headerID != "" {
				resp.Header.Set("Request-Id", tc.headerID)
			}
			apiErr := service.ClaudeRelayErrorHandler(c.Request.Context(), resp, privacy.ClaudeNativeEnabled(c))
			require.NotNil(t, apiErr)
			apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), "local-01"))
			apiErr.StatusCode = 502 // mapping for internal retry policy
			status, body := privacy.ClaudeErrorEnvelope(c, apiErr)
			want := gin.H{"type": "error", "error": types.ClaudeError{Type: tc.typ, Message: tc.wantMessage}}
			if tc.wantID != "" {
				want["request_id"] = tc.wantID
			}
			assert.Equal(t, tc.status, status)
			assert.Equal(t, want, body)
			assert.Equal(t, 502, apiErr.StatusCode)
			require.NoError(t, helper.RelayErrorData(c, types.RelayFormatClaude, apiErr))
			encoded, err := common.Marshal(want)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), strings.TrimPrefix(recorder.Body.String(), "event: error\ndata: "))
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
			status, body = privacy.ClaudeErrorEnvelope(c, apiErr)
			assert.Equal(t, 502, status)
			assert.NotContains(t, body, "request_id")
			assert.Contains(t, body["error"].(types.ClaudeError).Message, "(request id: local-01)")
			if tc.msg == missingSignature {
				assert.Equal(t, missingSignature+" (request id: local-01)", body["error"].(types.ClaudeError).Message)
			}
		})
	}
}

func TestClaudeNativeLocalErrorsStayLocal(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(common.RequestIdKey, "local")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{ClaudeNativePassthrough: true})
	e := types.NewErrorWithStatusCode(errors.New("field messages is required"), types.ErrorCodeInvalidRequest, 400)
	for _, channel := range []int{constant.ChannelTypeAnthropic, constant.ChannelTypeNewAPI, constant.ChannelTypeSub2API} {
		common.SetContextKey(c, constant.ContextKeyChannelType, channel)
		status, body := privacy.ClaudeErrorEnvelope(c, e)
		assert.Equal(t, 400, status)
		assert.Equal(t, gin.H{"type": "error", "error": types.ClaudeError{Type: "invalid_request_error", Message: "messages: At least one message is required"}}, body)
		assert.Equal(t, "new_api_error", privacy.ClientOpenAIError(c, e).Type)
	}
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	_, body := privacy.ClaudeErrorEnvelope(c, e)
	assert.Equal(t, types.ClaudeError{Type: "new_api_error", Message: "field messages is required (request id: local)"}, body["error"])
}
