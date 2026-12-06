package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func outputReservationTestMode(t *testing.T, mode string) {
	t.Helper()
	s := operation_setting.GetQuotaSetting()
	old, oldCount := *s, constant.CountToken
	s.OutputReserveMode = mode
	constant.CountToken = true
	t.Cleanup(func() { *s = old; constant.CountToken = oldCount })
}
func outputReservationFixture(t *testing.T, expr string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	c := testGinContext(t)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	info := &relaycommon.RelayInfo{
		Request: &dto.GeneralOpenAIRequest{}, RelayFormat: types.RelayFormatOpenAI,
		RelayMode: relayconstant.RelayModeChatCompletions, OriginModelName: "gpt-4",
		PriceData:             hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), QuotaPerUnit: 1e6, PreConsumeMultiplier: 1},
	}
	info.SetEstimatePromptTokens(10)
	return c, info
}

type outputReservationStub struct{ held, calls int }

func (s *outputReservationStub) Settle(int) error         { return nil }
func (s *outputReservationStub) Refund(*gin.Context)      {}
func (s *outputReservationStub) NeedsRefund() bool        { return false }
func (s *outputReservationStub) GetPreConsumedQuota() int { return s.held }
func (s *outputReservationStub) Reserve(q int) error      { return s.ReserveBeforeSubmit(q) }
func (s *outputReservationStub) ReserveBeforeSubmit(q int) error {
	s.calls++
	s.held = max(s.held, q)
	return nil
}

func TestTextOutputReservationModes(t *testing.T) {
	for _, mode := range []string{"off", "observe", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			outputReservationTestMode(t, mode)
			c, info := outputReservationFixture(t, "c")
			require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
			hold := &outputReservationStub{held: 20}
			info.Billing = hold
			const body = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":200}`
			req, err := http.NewRequest("POST", "http://127.0.0.1/mock", strings.NewReader(body))
			require.NoError(t, err)
			common.SetContextKey(c, constant.ContextKeyPromptTokens, 987654)
			require.Nil(t, ValidateTextOutputReservationHTTP(c, req, info))
			require.Equal(t, 987654, common.GetContextKeyInt(c, constant.ContextKeyPromptTokens))
			got, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, body, string(got))
			if mode == "off" {
				require.Nil(t, info.OutputReservation)
			} else {
				require.Equal(t, 200, info.OutputReservation.EstimatedQuota)
			}
			if mode == "enforce" {
				require.Equal(t, 200, hold.held)
				require.Equal(t, 1, hold.calls)
				require.True(t, info.ForcePreConsume)
				require.Equal(t, 200, info.PriceData.QuotaToPreConsume)
			} else {
				require.Equal(t, 20, hold.held)
				require.Zero(t, hold.calls)
				require.False(t, info.ForcePreConsume)
				require.Zero(t, info.PriceData.QuotaToPreConsume)
				require.Zero(t, info.TieredBillingSnapshot.EstimatedCompletionTokens)
			}
		})
	}
}

func TestTextOutputReservationGeminiEligibility(t *testing.T) {
	for _, mode := range []string{"off", "observe", "enforce"} {
		for _, stage := range []string{"native_request", "selected_channel", "fallback_channel"} {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				outputReservationTestMode(t, mode)
				c, info := outputReservationFixture(t, "p+c")
				if stage == "native_request" {
					info.Request = &dto.GeminiChatRequest{}
					info.RelayFormat = types.RelayFormatGemini
					info.RelayMode = relayconstant.RelayModeGemini
				}
				if stage == "selected_channel" {
					common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
				}
				apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20})
				if stage == "fallback_channel" {
					require.Nil(t, apiErr)
					common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
					apiErr = PrepareTieredBillingForSelectedGroup(c, info)
				}
				if mode == "enforce" {
					require.NotNil(t, apiErr)
					require.Equal(t, 400, apiErr.StatusCode)
					require.True(t, types.IsSkipRetryError(apiErr))
					require.Equal(t, unsupportedGeminiOutputBound, info.OutputReservation.Status)
					if stage != "fallback_channel" {
						require.False(t, info.ForcePreConsume)
						require.Zero(t, info.PriceData.QuotaToPreConsume)
					}
					return
				}
				require.Nil(t, apiErr)
				require.False(t, info.ForcePreConsume)
				require.Zero(t, info.PriceData.QuotaToPreConsume)
				if mode == "off" {
					require.Nil(t, info.OutputReservation)
				} else {
					require.Equal(t, 40, info.OutputReservation.EstimatedQuota)
				}
			})
		}
	}
}

func TestTextOutputReservationUnsupported(t *testing.T) {
	outputReservationTestMode(t, "enforce")
	for _, scenario := range []string{"no_cap", "disabled_count", "SDK", "websocket", "batch_completions", "search_model", "opaque_price"} {
		t.Run(scenario, func(t *testing.T) {
			c, info := outputReservationFixture(t, "c")
			meta := &types.TokenCountMeta{MaxTokens: 20}
			switch scenario {
			case "no_cap":
				meta.MaxTokens = 0
			case "disabled_count":
				constant.CountToken = false
				defer func() { constant.CountToken = true }()
			case "SDK":
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAws)
			case "websocket":
				c.Request.Header.Set("Upgrade", "websocket")
			case "batch_completions":
				info.RelayMode = relayconstant.RelayModeCompletions
			case "search_model":
				info.OriginModelName = "gpt-4-search-preview"
			case "opaque_price":
				info.TieredBillingSnapshot.ExprString = `param("price")*c`
			}
			apiErr := PrepareTextOutputReservation(c, info, meta)
			require.NotNil(t, apiErr)
			require.Equal(t, 400, apiErr.StatusCode)
			require.True(t, types.IsSkipRetryError(apiErr))
			require.Zero(t, info.PriceData.QuotaToPreConsume)
			require.False(t, info.ForcePreConsume)
		})
	}
}

func TestTextOutputReservationFinalPayload(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		format     types.RelayFormat
		ok         bool
	}{
		{"chat", `{"messages":[{"role":"user","content":"hi"}],"max_tokens":20}`, types.RelayFormatOpenAI, true},
		{"claude", `{"messages":[{"role":"user","content":"hi"}],"max_tokens":20}`, types.RelayFormatClaude, true},
		{"responses", `{"input":"hi","max_output_tokens":20}`, types.RelayFormatOpenAIResponses, true},
		{"gemini_observation", `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":20}}`, types.RelayFormatGemini, true},
		{"continue", `{"input":"hi","previous_response_id":"old","max_output_tokens":20}`, types.RelayFormatOpenAIResponses, false},
		{"tools", `{"tools":[{"type":"web_search"}],"max_output_tokens":20}`, types.RelayFormatOpenAIResponses, false},
		{"multiple", `{"n":2,"max_tokens":20}`, types.RelayFormatOpenAI, false},
		{"missing", `{"messages":[]}`, types.RelayFormatOpenAI, false},
		{"negative", `{"max_tokens":-1}`, types.RelayFormatOpenAI, false},
		{"overflow", `{"max_tokens":18446744073709551615}`, types.RelayFormatOpenAI, false},
		{"wrong_claude_cap", `{"max_output_tokens":20}`, types.RelayFormatClaude, false},
		{"wrong_gemini_cap", `{"max_tokens":20}`, types.RelayFormatGemini, false},
		{"wrong_responses_cap", `{"max_tokens":20}`, types.RelayFormatOpenAIResponses, false},
		{"web_search_options", `{"web_search_options":{},"max_tokens":20}`, types.RelayFormatOpenAI, false},
		{"search_model", `{"model":"gpt-4o-search-preview","max_tokens":20}`, types.RelayFormatOpenAI, false},
		{"opaque_item", `{"input":[{"type":"item_reference","id":"prior"}],"max_output_tokens":20}`, types.RelayFormatOpenAIResponses, false},
		{"fractional", `{"max_tokens":2.5}`, types.RelayFormatOpenAI, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap, _, err := textReservationPayload([]byte(tc.body), tc.format)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, 20, cap)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func outputReservationWallet(t *testing.T, id, keyID, amount int, expr string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	name := fmt.Sprintf("recovered-output-test-key-%d", keyID)
	seedToken(t, keyID, id, name, amount)
	c, info := outputReservationFixture(t, expr)
	c.Set("token_quota", amount)
	info.UserId, info.TokenId, info.TokenKey = id, keyID, name
	info.RequestId = fmt.Sprintf("recovered-output-test-request-%d", keyID)
	info.UserSetting = dto.UserSetting{BillingPreference: "wallet_only", QuotaWarningEnabled: boolPtr(false)}
	return c, info
}
func requireOutputReservationPG(t *testing.T) {
	t.Helper()
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL), "requires isolated PostgreSQL")
}
func TestTextOutputReservationPostgresReportedSamples(t *testing.T) {
	requireOutputReservationPG(t)
	outputReservationTestMode(t, "enforce")
	for _, pair := range [][2]int{{1064, 1274}, {96, 172}, {74, 960}} {
		t.Run(fmt.Sprint(pair), func(t *testing.T) {
			truncate(t)
			seedUser(t, 78101, 5000)
			c, info := outputReservationWallet(t, 78101, 78102, 5000, fmt.Sprintf("%d+c", pair[0]))
			require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: pair[1] - pair[0]}))
			require.Equal(t, pair[1], info.PriceData.QuotaToPreConsume)
			require.Nil(t, PreConsumeBilling(c, pair[1], info))
			require.Equal(t, pair[1], info.Billing.GetPreConsumedQuota())
			require.NoError(t, info.Billing.Settle(pair[1]))
			require.NoError(t, info.Billing.Settle(pair[1]))
			var row model.BillingFinalization
			var key model.Token
			assertUserBalances(t, 78101, 0, 5000-pair[1], 0)
			require.NoError(t, model.DB.First(&key, 78102).Error)
			require.Equal(t, 5000-pair[1], key.RemainQuota)
			require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&row).Error)
			require.Equal(t, "settled", row.State)
			require.Equal(t, pair[1], row.ActualQuota)
		})
	}
}

func TestTextOutputReservationPostgresConcurrentKeys(t *testing.T) {
	requireOutputReservationPG(t)
	outputReservationTestMode(t, "enforce")
	truncate(t)
	seedUser(t, 78201, 1000)
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	defer sqlDB.SetMaxOpenConns(1)
	const n = 12
	var info [n]*relaycommon.RelayInfo
	var ctx [n]*gin.Context
	var fails [n]*types.NewAPIError
	for i := range n {
		ctx[i], info[i] = outputReservationWallet(t, 78201, 78210+i, 1000, "c")
		require.Nil(t, PrepareTextOutputReservation(ctx[i], info[i], &types.TokenCountMeta{MaxTokens: 200}))
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; fails[i] = PreConsumeBilling(ctx[i], 200, info[i]) })
	}
	close(start)
	wg.Wait()
	admitted := 0
	for i, apiErr := range fails {
		if apiErr == nil {
			admitted++
			require.Equal(t, 200, info[i].Billing.GetPreConsumedQuota())
		} else {
			require.Equal(t, 403, apiErr.StatusCode)
		}
	}
	require.Equal(t, 5, admitted)
	assertUserBalances(t, 78201, 0, 0, 0)
	for i, apiErr := range fails {
		var key model.Token
		want := 1000
		if apiErr == nil {
			require.NoError(t, info[i].Billing.Settle(100))
			require.NoError(t, info[i].Billing.Settle(100))
			want = 900
		}
		require.NoError(t, model.DB.First(&key, info[i].TokenId).Error)
		require.Equal(t, want, key.RemainQuota)
	}
	assertUserBalances(t, 78201, 0, 500, 0)
	var rows []model.BillingFinalization
	require.NoError(t, model.DB.Where("user_id = ? AND state = ?", 78201, "settled").Find(&rows).Error)
	require.Len(t, rows, 5)
	for _, row := range rows {
		require.Equal(t, 100, row.ActualQuota)
	}
}

func TestTextOutputReservationPostgresRejectBeforeCharge(t *testing.T) {
	requireOutputReservationPG(t)
	outputReservationTestMode(t, "enforce")
	truncate(t)
	seedUser(t, 78301, 100)
	c, info := outputReservationWallet(t, 78301, 78302, 1000, "c")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 960}))
	apiErr := PreConsumeBilling(c, 960, info)
	require.NotNil(t, apiErr)
	require.Equal(t, 403, apiErr.StatusCode)
	assertUserBalances(t, 78301, 0, 100, 0)
	var key model.Token
	require.NoError(t, model.DB.First(&key, 78302).Error)
	require.Equal(t, 1000, key.RemainQuota)
	var count int64
	require.NoError(t, model.DB.Model(&model.BillingFinalization{}).Where("request_id = ?", info.RequestId).Count(&count).Error)
	require.Zero(t, count)
}

func TestTextOutputReservationPostgresUnknownNeverChargesBound(t *testing.T) {
	requireOutputReservationPG(t)
	for _, scenario := range []string{"no_usage", "estimated_usage", "unconfirmed_terminal", "interrupted_usage", "invalid_actual_price"} {
		t.Run(scenario, func(t *testing.T) {
			outputReservationTestMode(t, "enforce")
			s, _ := settlementDeadlineSession(t, "recovered-output-unknown-"+scenario, true, BillingSourceWallet)
			info := s.relayInfo
			info.Billing = s
			info.OutputReservation = &relaycommon.OutputReservationState{Mode: "enforce"}
			c := testGinContext(t)
			usage := &dto.Usage{PromptTokens: 70, CompletionTokens: 10, TotalTokens: 80}
			switch scenario {
			case "no_usage":
				usage = nil
			case "estimated_usage":
				usage.BillingUsage = &dto.BillingUsage{Estimated: true}
			case "unconfirmed_terminal":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed, true)
			case "interrupted_usage":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
			case "invalid_actual_price":
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: "1/c", QuotaPerUnit: 1e6, GroupRatio: 1}
				ok, actual, _ := TryTieredSettle(info, billingexpr.TokenParams{})
				require.True(t, ok)
				require.Zero(t, actual)
			}
			guardTextReservationUsage(c, info, usage)
			require.True(t, info.OutputReservation.SettlementBlocked)
			require.Error(t, SettleBilling(c, info, 100))
			s.Refund(c)
			var row model.BillingFinalization
			require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&row).Error)
			require.Equal(t, model.BillingDeliveryUnknown, row.State)
			require.Zero(t, row.ActualQuota)
			assertUserBalances(t, info.UserId, 0, 900, 0)
			var key model.Token
			require.NoError(t, model.DB.First(&key, info.TokenId).Error)
			require.Equal(t, 900, key.RemainQuota)
		})
	}
}

func TestTextOutputReservationModeFreezeAndLegacyMinimum(t *testing.T) {
	outputReservationTestMode(t, "enforce")
	c, info := outputReservationFixture(t, "c")
	info.TieredBillingSnapshot = nil
	info.PriceData.ModelRatio = .00001
	info.PriceData.CompletionRatio = 1
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	require.Equal(t, 1, info.PriceData.QuotaToPreConsume)
	operation_setting.GetQuotaSetting().OutputReserveMode = "off"
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	require.Equal(t, "enforce", info.OutputReservation.Mode)
	for _, mode := range []string{"", "off", "observe", "enforce"} {
		require.NoError(t, operation_setting.ValidateQuotaOption("quota_setting.output_reserve_mode", mode))
	}
	require.Error(t, operation_setting.ValidateQuotaOption("quota_setting.output_reserve_mode", "bad"))
}
