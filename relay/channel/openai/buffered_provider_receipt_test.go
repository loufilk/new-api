package openai

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestChatProviderFailureRetainsOnlyReportedUsage(t *testing.T) {
	for _, field := range []string{`"message":"busy"`, `"type":"server_error"`, `"code":"unavailable"`} {
		for _, measured := range []bool{false, true} {
			body := `{"error":{` + field + "}"
			if measured {
				body += `,"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}`
			}
			c, _, info, resp := responsesStreamFixture(t, strings.NewReader(body+"}"))
			info.IsStream = false
			info.RelayMode, info.RelayFormat = relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI
			info.SetEstimatePromptTokens(123)
			resp.StatusCode = http.StatusOK
			usage, problem := OpenaiHandler(c, info, resp)
			require.NotNil(t, problem)
			require.True(t, types.IsSkipRetryError(problem))
			require.Equal(t, http.StatusBadGateway, problem.StatusCode)
			require.False(t, c.Writer.Written())
			require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			if measured {
				require.NotNil(t, usage)
				require.Equal(t, 9, usage.TotalTokens)
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage))
			} else {
				require.Nil(t, usage)
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
			}
		}
	}
}
