package relay

import (
	"encoding/json"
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
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func plainScopedChatBillingDTO() *dto.GeneralOpenAIRequest {
	cap := uint(128)
	return &dto.GeneralOpenAIRequest{Model: "plain-model", MaxTokens: &cap, Messages: []dto.Message{{Role: "user", Content: "hello https://example.invalid/text-is-not-a-fetch"}}}
}

// These are narrow structural source regressions, not a claim that the request
// has an authenticated body receipt, selected native sender, or billing hold.
func TestScopedChatBillingDTOPlainTextBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*dto.GeneralOpenAIRequest)
	}{
		{"string", func(r *dto.GeneralOpenAIRequest) {}},
		{"text blocks", func(r *dto.GeneralOpenAIRequest) {
			r.Messages[0].Content = []any{map[string]any{"type": "text", "text": "first"}, map[string]any{"type": "text", "text": "second"}}
		}},
		{"completion cap", func(r *dto.GeneralOpenAIRequest) { r.MaxCompletionTokens, r.MaxTokens = r.MaxTokens, nil }},
		{"stream usage", func(r *dto.GeneralOpenAIRequest) {
			stream := true
			r.Stream, r.StreamOptions, r.Store = &stream, &dto.StreamOptions{IncludeUsage: true}, json.RawMessage(`false`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := plainScopedChatBillingDTO()
			tc.edit(r)
			require.True(t, scopedChatBillingDTOIsPlainText(r))
		})
	}
}

func TestScopedChatBillingDTORejectsBeforeMethodsOrMedia(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*dto.GeneralOpenAIRequest)
	}{
		{"nil cap", func(r *dto.GeneralOpenAIRequest) { r.MaxTokens = nil }},
		{"zero cap", func(r *dto.GeneralOpenAIRequest) { *r.MaxTokens = 0 }},
		{"oversize cap", func(r *dto.GeneralOpenAIRequest) { *r.MaxTokens = uint(common.MaxRequestTokens) + 1 }},
		{"ambiguous cap", func(r *dto.GeneralOpenAIRequest) { r.MaxCompletionTokens = r.MaxTokens }},
		{"model modifier", func(r *dto.GeneralOpenAIRequest) { r.Model = "gpt-5.6-sol-high" }},
		{"empty messages", func(r *dto.GeneralOpenAIRequest) { r.Messages = nil }},
		{"too many messages", func(r *dto.GeneralOpenAIRequest) { r.Messages = make([]dto.Message, 8193) }},
		{"oversize text", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = strings.Repeat("x", service.MaxScopedTextIngressBytes) }},
		{"invalid utf8", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = string([]byte{0xff}) }},
		{"role", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Role = "tool" }},
		{"empty tools present", func(r *dto.GeneralOpenAIRequest) { r.Tools = []dto.ToolCallRequest{} }},
		{"null tools raw", func(r *dto.GeneralOpenAIRequest) { r.Functions = json.RawMessage(`null`) }},
		{"extension", func(r *dto.GeneralOpenAIRequest) { r.ExtraBody = json.RawMessage(`{}`) }},
		{"store true", func(r *dto.GeneralOpenAIRequest) { r.Store = json.RawMessage(`true`) }},
		{"reasoning that MarshalJSON may drop", func(r *dto.GeneralOpenAIRequest) { r.ThinkingBudget = json.RawMessage(`7`) }},
		{"stream extension", func(r *dto.GeneralOpenAIRequest) { r.StreamOptions = &dto.StreamOptions{IncludeObfuscation: true} }},
		{"nil content", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = nil }},
		{"media map", func(r *dto.GeneralOpenAIRequest) {
			r.Messages[0].Content = []any{map[string]any{"type": "image_url", "image_url": "https://example.invalid/private"}}
		}},
		{"text plus hidden field", func(r *dto.GeneralOpenAIRequest) {
			r.Messages[0].Content = []any{map[string]any{"type": "text", "text": "x", "file": nil}}
		}},
		{"media cache survives content replacement", func(r *dto.GeneralOpenAIRequest) {
			r.Messages[0].SetMediaContent([]dto.MediaContent{{Type: "image_url", ImageUrl: "https://example.invalid/private"}})
			r.Messages[0].Content = "apparently text"
		}},
		{"message tool control", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Tools = json.RawMessage(`[]`) }},
		{"unknown content with methods", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = scopedBillingNoMethods{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := plainScopedChatBillingDTO()
			tc.edit(r)
			require.False(t, scopedChatBillingDTOIsPlainText(r))
		})
	}
	require.False(t, scopedChatBillingDTOIsPlainText(nil))
}

type scopedBillingNoMethods struct{}

func (scopedBillingNoMethods) MarshalJSON() ([]byte, error) { panic("must not marshal") }
func (scopedBillingNoMethods) String() string               { panic("must not format") }
func (scopedBillingNoMethods) GetTokenCountMeta() *types.TokenCountMeta {
	panic("must not estimate or parse content")
}
func (scopedBillingNoMethods) IsStream(*http.Request) bool { panic("must not invoke request") }
func (scopedBillingNoMethods) SetModelName(string)         { panic("must not mutate request") }

func TestScopedChatBillingHandoffNeverRepinsMissingDecision(t *testing.T) {
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUserId, 7)
		common.SetContextKey(c, constant.ContextKeyTokenId, 11)
		originalContext := c.Request.Context()
		for _, info := range []*relaycommon.RelayInfo{
			nil,
			{UserId: 7, TokenId: 11, RelayFormat: types.RelayFormatClaude},
			{UserId: 7, TokenId: 11, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions, Request: scopedBillingNoMethods{}},
			{UserId: 7, TokenId: 12, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions, Request: plainScopedChatBillingDTO()},
		} {
			apiErr := CheckScopedChatBillingHandoff(c, info)
			require.NotNil(t, apiErr)
			require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
			require.True(t, types.IsSkipRetryError(apiErr))
			require.Equal(t, "scoped_chat_billing_handoff_unavailable", string(apiErr.GetErrorCode()))
			require.True(t, originalContext == c.Request.Context(), "checker must preserve the exact request context")
		}
		_, _, err := service.PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
		require.Error(t, err, "the checker must not manufacture the missing pin")
		c.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	require.Equal(t, http.StatusNoContent, response.Code)
}
