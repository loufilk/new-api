package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestBillingQuoteUsesCapturedQuotaPolicy(t *testing.T) {
	old := config.GlobalConfig.ExportAllConfigs()
	oldCount := constant.CountToken
	oldModelPrice := ratio_setting.ModelPrice2JSONString()
	oldModelRatio := ratio_setting.ModelRatio2JSONString()
	oldCompletion := ratio_setting.CompletionRatio2JSONString()
	oldCache, err := common.Marshal(ratio_setting.GetCacheRatioCopy())
	require.NoError(t, err)
	oldCreateCache, err := common.Marshal(ratio_setting.GetCreateCacheRatioCopy())
	require.NoError(t, err)
	oldGroup := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		constant.CountToken = oldCount
		require.NoError(t, config.GlobalConfig.LoadFromDB(old))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldModelPrice))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldModelRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
		require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(string(oldCache)))
		require.NoError(t, ratio_setting.UpdateCreateCacheRatioByJSONString(string(oldCreateCache)))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroup))
	})
	constant.CountToken = true
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"quota-snapshot-fixed-zero":0}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"quota-snapshot-ratio":1.5}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"quota-snapshot-ratio":2}`))
	require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(`{"quota-snapshot-ratio":1}`))
	require.NoError(t, ratio_setting.UpdateCreateCacheRatioByJSONString(`{"quota-snapshot-ratio":0}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"quota-snapshot-paid":1,"quota-snapshot-free":0}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"quota-snapshot-tiered":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"quota-snapshot-tiered":"p * 3 + c * 15"}`,
	}))

	for _, tc := range []struct {
		name, model, group   string
		capturedMultiplier   string
		wantStateMultiplier  float64
		wantTieredMultiplier float64
		wantPrice, wantBound int
		wantFree             bool
	}{
		{"ratio", "quota-snapshot-ratio", "quota-snapshot-paid", "2.5", 2.5, 0, 375, 435, false},
		{"fractional ratio", "quota-snapshot-ratio", "quota-snapshot-paid", "0.5", 1, 0, 75, 210, false},
		{"tiered", "quota-snapshot-tiered", "quota-snapshot-paid", "2.5", 2.5, 2.5, 375, 1125, false},
		{"fractional tiered", "quota-snapshot-tiered", "quota-snapshot-paid", "0.5", 1, 0.5, 75, 450, false},
		{"fixed free policy", "quota-snapshot-fixed-zero", "quota-snapshot-paid", "2.5", 2.5, 0, 0, 0, true},
		{"tiered free policy", "quota-snapshot-tiered", "quota-snapshot-free", "2.5", 2.5, 2.5, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := func(mode, multiplier, freePreConsume string) {
				t.Helper()
				found, err := config.GlobalConfig.Update("quota_setting", map[string]string{
					"output_reserve_mode":           mode,
					"pre_consume_multiplier":        multiplier,
					"enable_free_model_pre_consume": freePreConsume,
				})
				require.NoError(t, err)
				require.True(t, found)
			}
			update("observe", tc.capturedMultiplier, "false")
			captured := operation_setting.SnapshotQuotaSetting()
			// Deterministically publish distinct live settings before evaluating
			// the captured request's real price and real output reserve.
			update("enforce", "10", "true")
			live := operation_setting.SnapshotQuotaSetting()
			require.Equal(t, "enforce", live.OutputReserveMode)
			require.Equal(t, 10.0, live.PreConsumeMultiplier)
			require.True(t, live.EnableFreeModelPreConsume)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			info := &relaycommon.RelayInfo{
				Request: &dto.GeneralOpenAIRequest{}, RelayFormat: types.RelayFormatOpenAI,
				RelayMode: relayconstant.RelayModeChatCompletions, OriginModelName: tc.model,
				UserGroup: tc.group, UsingGroup: tc.group,
			}
			info.SetEstimatePromptTokens(100)
			meta := &types.TokenCountMeta{MaxTokens: 20}
			require.Nil(t, prepareRequestBillingQuote(c, info, 100, meta, captured))
			require.Equal(t, tc.wantPrice, info.PriceData.QuotaToPreConsume)
			require.Equal(t, tc.wantFree, info.PriceData.FreeModel)
			require.NotNil(t, info.OutputReservation)
			require.Equal(t, "observe", info.OutputReservation.Mode)
			require.Equal(t, "quoted", info.OutputReservation.Status)
			require.Equal(t, tc.wantStateMultiplier, info.OutputReservation.InputMultiplier)
			require.Equal(t, tc.wantBound, info.OutputReservation.EstimatedQuota)
			require.False(t, info.ForcePreConsume)
			require.Nil(t, info.Billing)
			if tc.wantTieredMultiplier != 0 {
				require.NotNil(t, info.TieredBillingSnapshot)
				require.Equal(t, tc.wantTieredMultiplier, info.TieredBillingSnapshot.PreConsumeMultiplier)
				require.Zero(t, info.TieredBillingSnapshot.EstimatedCompletionTokens)
			} else {
				require.Nil(t, info.TieredBillingSnapshot)
			}
		})
	}
}

func TestTaskQuoteRefusalDoesNotCountAsModelOutage(t *testing.T) {
	require.NoError(t, i18n.Init())
	before := config.GlobalConfig.ExportAllConfigs()
	ratios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(before))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(ratios))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"task-quote-only":"tiered_expr","broken-quote":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"task-quote-only":"tier(\"task\",u(\"seconds\")*0.1)"}`,
	}))
	for _, tc := range []struct {
		name, model string
		attempted   bool
		want        perfmetrics.Outcome
	}{
		{"incompatible endpoint", "task-quote-only", false, perfmetrics.OutcomeIgnored},
		{"earlier dispatch remains visible", "task-quote-only", true, perfmetrics.OutcomeFailure},
		{"missing price expression remains visible", "broken-quote", false, perfmetrics.OutcomeFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(c, constant.ContextKeyUpstreamRequestAttempted, tc.attempted)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.model, UsingGroup: "default", UserGroup: "default",
				Request:   &dto.GeneralOpenAIRequest{Model: tc.model},
				RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
			}
			err := prepareRequestBillingQuote(c, info, 2, &types.TokenCountMeta{}, operation_setting.SnapshotQuotaSetting())
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadRequest, err.StatusCode)
			assert.Equal(t, types.ErrorCodeModelPriceError, err.GetErrorCode())
			assert.Nil(t, info.Billing)
			assert.Nil(t, info.TieredBillingSnapshot)
			assert.Zero(t, info.PriceData.QuotaToPreConsume)
			assert.Equal(t, tc.want, perfmetrics.ClassifyRelayOutcome(c.Request.Context(), info, err))
		})
	}
}
