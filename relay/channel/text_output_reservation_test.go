package channel

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type outputHTTPReservation struct {
	held int
	err  error
}

func (s *outputHTTPReservation) Settle(int) error         { return nil }
func (s *outputHTTPReservation) Refund(*gin.Context)      {}
func (s *outputHTTPReservation) NeedsRefund() bool        { return false }
func (s *outputHTTPReservation) GetPreConsumedQuota() int { return s.held }
func (s *outputHTTPReservation) Reserve(q int) error      { return s.ReserveBeforeSubmit(q) }
func (s *outputHTTPReservation) ReserveBeforeSubmit(q int) error {
	if s.err != nil {
		return s.err
	}
	s.held = max(s.held, q)
	return nil
}

func TestTextOutputReservationActualHTTPDispatch(t *testing.T) {
	oldCount := constant.CountToken
	constant.CountToken = true
	t.Cleanup(func() { constant.CountToken = oldCount })
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	const chat = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":200}`
	const gemini = `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":200,"thinkingConfig":{"thinkingBudget":300},"responseModalities":["TEXT","IMAGE"]}}`
	for _, tc := range []struct {
		name, body, mode string
		format           types.RelayFormat
		funds, dispatch  bool
		wantHold         int
		wantError        string
	}{
		{"raised_cap", chat, "enforce", types.RelayFormatOpenAI, true, true, 200, ""},
		{"insufficient", chat, "enforce", types.RelayFormatOpenAI, false, false, 20, "synthetic insufficient funds"},
		{"missing_cap", `{"messages":[]}`, "enforce", types.RelayFormatOpenAI, true, false, 20, "unsupported_payload"},
		{"continuation", `{"input":"hi","previous_response_id":"prior","max_output_tokens":200}`, "enforce", types.RelayFormatOpenAIResponses, true, false, 20, "unsupported_payload"},
		{"nested_content_duplicate", `{"model":"gpt-4","messages":[{"role":"user","content":[{"type":"image_url","image_url":"https://fixture.invalid/image"}],"content":"hi"}],"max_tokens":200}`, "enforce", types.RelayFormatOpenAI, true, false, 20, "unsupported_payload"},
		{"nested_type_duplicate", `{"model":"gpt-4","input":[{"type":"item_reference","type":"input_text","text":"hi"}],"max_output_tokens":200}`, "enforce", types.RelayFormatOpenAIResponses, true, false, 20, "unsupported_payload"},
		{"nested_type_case_alias", `{"model":"gpt-4","messages":[{"role":"user","content":[{"Type":"image","source":"opaque","text":"hi"}]}],"max_tokens":200}`, "enforce", types.RelayFormatClaude, true, false, 20, "unsupported_payload"},
		{"nested_escaped_duplicate", `{"model":"gpt-4","messages":[{"role":"user","content":[{"type":"image_url"}],"con\u0074ent":"hi"}],"max_tokens":200}`, "enforce", types.RelayFormatOpenAI, true, false, 20, "unsupported_payload"},
		{"nested_duplicate_observe_preserves_wire", `{"model":"gpt-4","messages":[{"role":"user","content":[{"type":"image_url"}],"content":"hi"}],"max_tokens":200}`, "observe", types.RelayFormatOpenAI, true, true, 20, ""},
		{"observe_blocks_nothing", `{"messages":[]}`, "observe", types.RelayFormatOpenAI, false, true, 20, ""},
		{"gemini_off", gemini, "off", types.RelayFormatGemini, false, true, 20, ""},
		{"gemini_observe", gemini, "observe", types.RelayFormatGemini, false, true, 20, ""},
		{"gemini_enforce", gemini, "enforce", types.RelayFormatGemini, true, false, 20, "gemini_output_bound_unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var received string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(r.Body)
				received = string(b)
				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			common.SetContextKey(c, constant.ContextKeyPromptTokens, 7654)
			hold := &outputHTTPReservation{held: 20}
			if tc.name == "insufficient" {
				hold.err = fmt.Errorf("%s: %w", tc.wantError, moneyport.ErrWalletInsufficientBalance)
			} else if !tc.funds {
				hold.err = errors.New("synthetic insufficient funds")
			}
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{}, RelayFormat: types.RelayFormatOpenAI, FinalRequestRelayFormat: tc.format, Billing: hold,
				PriceData:             hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{ExprString: "c", QuotaPerUnit: 1e6, PreConsumeMultiplier: 1},
			}
			if tc.mode != "off" {
				info.OutputReservation = &relaycommon.OutputReservationState{Mode: tc.mode, InputMultiplier: 1}
			}
			req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstream.URL, strings.NewReader(tc.body))
			require.NoError(t, err)
			resp, err := DoRequest(c, req, info)
			if tc.dispatch {
				require.NoError(t, err)
				require.NotNil(t, resp)
				resp.Body.Close()
				require.EqualValues(t, 1, calls.Load())
				require.Equal(t, tc.body, received)
				if tc.name == "gemini_observe" {
					require.Equal(t, "would_reserve", info.OutputReservation.Status)
					require.Equal(t, 200, info.OutputReservation.EstimatedQuota)
				}
			} else {
				require.Nil(t, resp)
				require.Zero(t, calls.Load())
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestUnsent))
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestAttempted))
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				require.True(t, types.IsSkipRetryError(apiErr))
				if tc.name == "insufficient" {
					require.ErrorIs(t, err, hold.err)
					require.ErrorIs(t, err, moneyport.ErrWalletInsufficientBalance)
					require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
					require.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
					require.Equal(t, i18n.T(c, i18n.MsgQuotaInsufficient), apiErr.Error())
					require.NotContains(t, apiErr.Error(), tc.wantError)
					require.NotContains(t, apiErr.ToOpenAIError().Message, tc.wantError)
				} else {
					require.ErrorContains(t, err, tc.wantError)
				}
				if tc.name == "gemini_enforce" {
					require.Equal(t, 400, apiErr.StatusCode)
				}
			}
			require.Equal(t, tc.wantHold, hold.held)
			require.Equal(t, 7654, common.GetContextKeyInt(c, constant.ContextKeyPromptTokens))
		})
	}
}
