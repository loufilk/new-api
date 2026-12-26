package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/deepseek"
	"github.com/QuantumNous/new-api/relay/channel/moonshot"
	"github.com/QuantumNous/new-api/relay/channel/sub2api"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tool history may have two separate assistant turns. Neither adaptor may
// merge the second call into the first, or attach its reasoning to the user.
func TestMultiTurnToolHistoryThroughChatAdaptors(t *testing.T) {
	for _, name := range []string{"deepseek-v4.1-flash", "kimi-k3"} {
		t.Run(name, func(t *testing.T) {
			request := dto.OpenAIResponsesRequest{Model: name, Input: []byte(`[
    {"role":"user","content":"look up both items"},
    {"type":"reasoning","summary":[{"type":"summary_text","text":"first turn"}]},
    {"type":"function_call","call_id":"a","name":"lookup","arguments":"{}"},
    {"type":"function_call_output","call_id":"a","output":"first"},
    {"type":"reasoning","summary":[{"type":"summary_text","text":"second turn"}]},
    {"type":"function_call","call_id":"b","name":"lookup","arguments":"{}"},
    {"type":"function_call_output","call_id":"b","output":"second"}
   ]`)}
			chat, err := relayconvert.ResponsesRequestToChatCompletionsRequest(&request)
			require.NoError(t, err)
			info := &relaycommon.RelayInfo{OriginModelName: name, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: name}}
			var converted any
			if strings.HasPrefix(name, "deepseek") {
				converted, err = (&deepseek.Adaptor{}).ConvertOpenAIRequest(nil, info, chat)
			} else {
				converted, err = (&moonshot.Adaptor{}).ConvertOpenAIRequest(nil, info, chat)
			}
			require.NoError(t, err)
			raw, err := common.Marshal(converted)
			require.NoError(t, err)
			var wire dto.GeneralOpenAIRequest
			require.NoError(t, common.Unmarshal(raw, &wire))
			require.Len(t, wire.Messages, 5)
			assert.Equal(t, "user", wire.Messages[0].Role)
			for i, call := range []string{"a", "b"} {
				turn, result := wire.Messages[1+2*i], wire.Messages[2+2*i]
				require.Equal(t, "assistant", turn.Role)
				assert.Equal(t, []string{"first turn", "second turn"}[i], turn.GetReasoningContent())
				calls := turn.ParseToolCalls()
				require.Len(t, calls, 1)
				assert.Equal(t, call, calls[0].ID)
				assert.Equal(t, "tool", result.Role)
				assert.Equal(t, call, result.ToolCallId)
			}
		})
	}
}

func TestClaudePassthroughHistoryAndSystemAreNotRewritten(t *testing.T) {
	const body = `{"model":"claude-opus-5-5","max_tokens":4096,"thinking":{"type":"adaptive","display":"summarized"},"system":[{"type":"text","text":"first"},{"type":"text","text":"second"}],"messages":[{"role":"user","content":"use tool"},{"role":"assistant","content":[{"type":"thinking","thinking":"fixture","signature":"opaque-fixture"},{"type":"tool_use","id":"call1","name":"lookup","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call1","content":"ok"}]}]}`
	for _, raw := range []string{body, strings.Replace(body, `,"signature":"opaque-fixture"`, "", 1), strings.Replace(body, "summarized", "unsupported", 1), strings.Replace(body, `"type":"text"`, `"type":"other"`, 1)} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		t.Cleanup(func() { common.CleanupBodyStorage(c) })
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeSub2API, ChannelSetting: dto.ChannelSettings{PassThroughBodyEnabled: true, SystemPrompt: "configured-prompt", SystemPromptOverride: true}}}
		reader, closer, apiErr := preparePassThroughBody(c, info)
		require.Nil(t, apiErr)
		data, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, closer.Close())
		assert.Equal(t, raw, string(data), "pure passthrough cannot repair or discard signed history")
	}
	var req dto.ClaudeRequest
	require.NoError(t, common.UnmarshalJsonStr(body, &req))
	info := &relaycommon.RelayInfo{OriginModelName: req.Model, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeSub2API}}
	copy, err := common.DeepCopy(&req)
	require.NoError(t, err)
	converted, err := (&sub2api.Adaptor{}).ConvertClaudeRequest(nil, info, copy)
	require.NoError(t, err)
	encoded, err := common.Marshal(converted)
	require.NoError(t, err)
	assert.JSONEq(t, body, string(encoded), "the native adaptor also preserves the original signature, display and system blocks")
}
