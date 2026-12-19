package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An attempt that has built its upstream body keeps only the settings of the
// request while the upstream answers. The attempt after it must still send
// everything the client sent.
func TestReleasedRequestPayloadIsSentAgainOnRetry(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	oldPolicy, oldPassThrough := settings.ChatCompletionsToResponsesPolicy, settings.PassThroughRequestEnabled
	settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{}
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() {
		settings.ChatCompletionsToResponsesPolicy, settings.PassThroughRequestEnabled = oldPolicy, oldPassThrough
	})
	service.InitHttpClient()

	cases := []struct {
		name, path, model, raw string
		format                 types.RelayFormat
		channelType            int
		attempt                func(*gin.Context, *relaycommon.RelayInfo) *types.NewAPIError
		payload                func(dto.Request) int
	}{
		{
			name: "chat completions", path: "/v1/chat/completions", model: "gpt-test", format: types.RelayFormatOpenAI, channelType: constant.ChannelTypeOpenAI,
			raw:     `{"model":"gpt-test","n":2,"max_tokens":64,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"the client's question"}],"tools":[{"type":"function","function":{"name":"lookup","description":"Look it up"}}]}`,
			attempt: TextHelper,
			payload: func(r dto.Request) int {
				request := r.(*dto.GeneralOpenAIRequest)
				return len(request.Messages) + len(request.Tools)
			},
		},
		{
			name: "messages", path: "/v1/messages", model: "claude-test", format: types.RelayFormatClaude, channelType: constant.ChannelTypeAnthropic,
			raw:     `{"model":"claude-test","max_tokens":64,"system":"be brief","messages":[{"role":"user","content":"the client's question"}],"tools":[{"name":"lookup","description":"Look it up","input_schema":{"type":"object"}}]}`,
			attempt: ClaudeHelper,
			payload: func(r dto.Request) int {
				request := r.(*dto.ClaudeRequest)
				tools, _ := request.Tools.([]any)
				return len(request.Messages) + len(tools)
			},
		},
		{
			name: "responses", path: "/v1/responses", model: "gpt-test", format: types.RelayFormatOpenAIResponses, channelType: constant.ChannelTypeOpenAI,
			raw:     `{"model":"gpt-test","max_output_tokens":64,"instructions":"be brief","input":[{"role":"user","content":"the client's question"}],"tools":[{"type":"function","name":"lookup","description":"Look it up"}]}`,
			attempt: ResponsesHelper,
			payload: func(r dto.Request) int {
				request := r.(*dto.OpenAIResponsesRequest)
				return len(request.Input) + len(request.Instructions) + len(request.Tools)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan []byte, 2)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				received <- body
				// A rejection ends the attempt before any billing.
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"synthetic rejection","type":"invalid_request_error"}}`)
			}))
			defer upstream.Close()

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "synthetic-test-key")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.model)

			request, err := helper.GetAndValidateRequest(c, tc.format)
			require.NoError(t, err)
			info, err := relaycommon.GenRelayInfo(c, tc.format, request, nil)
			require.NoError(t, err)
			info.ReleaseRequestPayload = true

			require.NotNil(t, tc.attempt(c, info))
			first := <-received
			require.True(t, info.RequestPayloadReleased)
			assert.Zero(t, tc.payload(info.Request), "the settings-only copy keeps no messages or tools")
			assert.Positive(t, tc.payload(request), "the request the client sent is not changed")

			// An attempt that was not given the request again sends nothing.
			unrestored := tc.attempt(c, info)
			require.NotNil(t, unrestored)
			require.ErrorIs(t, unrestored, relaycommon.ErrRequestPayloadReleased)
			require.Empty(t, received)

			require.NoError(t, helper.RestoreRequestPayload(c, info, tc.format))
			require.False(t, info.RequestPayloadReleased)
			require.NotNil(t, tc.attempt(c, info))
			second := <-received
			assert.Contains(t, string(first), "the client's question")
			assert.JSONEq(t, string(first), string(second))
		})
	}
}

// Without the switch the decoded request is the one every attempt reads.
func TestRequestPayloadIsKeptWhenReleaseIsOff(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{Model: "gpt-test", Messages: []dto.Message{{Role: "user", Content: "hello"}}}
	info := &relaycommon.RelayInfo{Request: request}
	info.ReleaseBuiltRequestPayload()
	assert.Same(t, request, info.Request)
	assert.False(t, info.RequestPayloadReleased)

	// A request type with nothing to leave behind stays as it is.
	embedding := &dto.EmbeddingRequest{Model: "embed-test"}
	info = &relaycommon.RelayInfo{Request: embedding, ReleaseRequestPayload: true}
	info.ReleaseBuiltRequestPayload()
	assert.Same(t, embedding, info.Request)
	assert.False(t, info.RequestPayloadReleased)
}
