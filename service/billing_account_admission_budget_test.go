package service

import (
	"crypto/sha256"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBillingAdmissionInitialBudgetCoversNativeSerializationWithoutMutation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
	}{
		{"plain", `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":20}`},
		{"stream adds usage", `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":20,"stream":true}`},
		{"stream preserves usage", `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":20,"stream":true,"stream_options":{"include_usage":true}}`},
		{"explicit nonstream", `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":20,"stream":false}`},
		{"unicode and escaped text parts", `{"model":"gpt-4","messages":[{"role":"user","name":"guest","content":[{"type":"text","text":"你好 🙂 <>&"}]}],"max_completion_tokens":20,"stream":true}`},
		{"pass through whitespace", "{\n  \"model\": \"gpt-4\",\n  \"messages\": [{\"role\": \"user\", \"content\": \"hi\"}],\n  \"max_tokens\": 20\n}" + strings.Repeat(" ", 512)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.NoError(t, ValidateScopedTextIngressShape(body, types.RelayFormatOpenAI))
			original, facts, err := decodeScopedChatBodyDTO(body)
			require.NoError(t, err)
			before, err := common.DeepCopy(original)
			require.NoError(t, err)
			storage, err := common.CreateBodyStorage(body)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, storage.Close()) })
			_, err = storage.Seek(3, io.SeekStart)
			require.NoError(t, err)
			pin := &billingAdmissionIngressPin{original: original, facts: facts, storage: storage, digest: sha256.Sum256(body)}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, original.Model)
			c.Set("original_prompt_tokens", 10)
			keys := maps.Clone(c.Keys)
			info := &relaycommon.RelayInfo{Request: original, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions}
			info.SetEstimatePromptTokens(10)
			estimate, err := billingAdmissionInitialInputEstimate(c, info, pin)
			require.NoError(t, err)

			wire := *original
			wire.StreamOptions = nil
			if facts.stream {
				wire.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
			}
			encoded, err := common.Marshal(&wire)
			require.NoError(t, err)
			_, meta, err := textReservationPayloadForScope(encoded, types.RelayFormatOpenAI, true)
			require.NoError(t, err)
			finalEstimate, err := textReservationInputEstimate(c, info, encoded, types.RelayFormatOpenAI, meta)
			require.NoError(t, err)
			require.GreaterOrEqual(t, estimate, finalEstimate, "normal native serialization must not require another wallet debit")
			require.GreaterOrEqual(t, estimate, len(body), "an unchanged pass-through body keeps its conservative byte bound")
			require.Equal(t, before, original)
			require.Same(t, original, info.Request)
			require.Equal(t, 10, info.GetEstimatePromptTokens(), "prediction cannot alter fallback usage")
			require.Equal(t, keys, c.Keys)
			cursor, err := storage.Seek(0, io.SeekCurrent)
			require.NoError(t, err)
			require.EqualValues(t, 3, cursor)
			stored, err := storage.Bytes()
			require.NoError(t, err)
			require.Equal(t, body, stored)
		})
	}
}
