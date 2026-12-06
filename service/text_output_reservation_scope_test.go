package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func scopedReservationConfigFixture(t *testing.T, raw string) {
	t.Helper()
	old := textOutputReservationTargetConfig.Load()
	t.Cleanup(func() { textOutputReservationTargetConfig.Store(old) })
	require.NoError(t, ConfigureTextOutputReservationTargets(raw))
}

func scopedReservationRequestFixture(t *testing.T, id, infoID int, f func(*gin.Context, *relaycommon.RelayInfo)) {
	t.Helper()
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		// Model what authenticated TokenAuth supplies after resolving a Key. The
		// fixture deliberately gives every caller identical claimed metadata.
		common.SetContextKey(c, constant.ContextKeyUserId, id)
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		_, info := outputReservationFixture(t, "c")
		info.ChannelMeta = &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI, ApiType: constant.APITypeOpenAI,
			UpstreamModelName: info.GetOriginModelName(),
		}
		info.TieredBillingSnapshot.ModelName = info.GetBillingModelName()
		info.UserId = infoID
		f(c, info)
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?user_id=7", strings.NewReader(`{"user":"7"}`))
	req.Header.Set("X-User-ID", "7")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusNoContent, w.Code)
}

func TestScopedTextOutputReservationModes(t *testing.T) {
	for _, tc := range []struct {
		name, config, global, wantMode string
		id, infoID                     int
		wantForce                      bool
	}{
		{"unset inert", "", "", "", 7, 7, false},
		{"selected", "7:chat", "off", "enforce", 7, 7, true},
		{"different account", "7:chat", "off", "", 8, 8, false},
		{"different endpoint", "7:responses", "off", "", 7, 7, false},
		{"unauthenticated", "7:chat", "off", "", 0, 7, false},
		{"identity mismatch", "7:chat", "off", "", 7, 8, false},
		{"existing observe wins", "7:chat", "observe", "observe", 7, 7, false},
		{"existing enforce wins", "7:chat", "enforce", "enforce", 8, 8, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedReservationConfigFixture(t, tc.config)
			outputReservationTestMode(t, tc.global)
			scopedReservationRequestFixture(t, tc.id, tc.infoID, func(c *gin.Context, info *relaycommon.RelayInfo) {
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				require.Equal(t, tc.wantForce, info.ForcePreConsume)
				if tc.wantMode == "" {
					require.Nil(t, info.OutputReservation)
					return
				}
				require.Equal(t, tc.wantMode, info.OutputReservation.Mode)
				if tc.wantForce {
					require.Equal(t, 20, info.PriceData.QuotaToPreConsume)
				} else {
					require.Zero(t, info.PriceData.QuotaToPreConsume)
				}
			})
		})
	}
}

func TestScopedTextOutputReservationStaysEnforcedAndRejectsUnsupported(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{})
		require.NotNil(t, apiErr)
		require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
		require.Nil(t, info.Billing)
	})
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		info.Request = &dto.ImageRequest{}
		apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20})
		require.NotNil(t, apiErr)
		require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
		require.Nil(t, info.Billing)
	})
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		meta := &types.TokenCountMeta{MaxTokens: 20}
		require.Nil(t, PrepareTextOutputReservation(c, info, meta))
		operation_setting.GetQuotaSetting().OutputReserveMode = "observe"
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
		apiErr := CheckTextOutputReservationTransport(c, info)
		require.NotNil(t, apiErr)
		require.Equal(t, "enforce", info.OutputReservation.Mode)
		require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		hold := &outputReservationStub{held: 20}
		info.Billing = hold
		info.FinalRequestRelayFormat = types.RelayFormatGemini
		apiErr = ValidateTextOutputReservationHTTP(c, nil, info)
		require.NotNil(t, apiErr)
		require.Equal(t, unsupportedGeminiOutputBound, info.OutputReservation.Status)
		require.Zero(t, hold.calls)
		info.FinalRequestRelayFormat = types.RelayFormatOpenAI
		const unbounded = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":200,"tools":[{"type":"function","function":{"name":"lookup"}}]}`
		req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1/mock", strings.NewReader(unbounded))
		require.NoError(t, err)
		apiErr = ValidateTextOutputReservationHTTP(c, req, info)
		require.NotNil(t, apiErr)
		require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		require.Zero(t, hold.calls)
		// A compatible body uses the same owner for the larger hold, despite
		// the changed global option. No transport is called in this fixture.
		const bounded = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":200}`
		req, err = http.NewRequest(http.MethodPost, "http://127.0.0.1/mock", strings.NewReader(bounded))
		require.NoError(t, err)
		require.Nil(t, ValidateTextOutputReservationHTTP(c, req, info))
		require.Equal(t, 200, hold.held)
		require.Equal(t, 1, hold.calls)
		require.Equal(t, "enforce", info.OutputReservation.Mode)
	})
}

func TestScopedTextOutputReservationInvalidStartupConfigIsRedacted(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	const invalid = "7000143:chat,8000238:unknown"
	err := ConfigureTextOutputReservationTargets(invalid)
	require.ErrorIs(t, err, outputreservationscope.ErrInvalidTargets)
	require.NotContains(t, err.Error(), "7000143")
	require.NotContains(t, err.Error(), "8000238")
	require.Nil(t, textOutputReservationTargetConfig.Load())
}

func TestScopedTextOutputReservationUnsupportedPreparationBoundaries(t *testing.T) {
	// These cases exercise the ordinary registered chat route before any billing
	// owner or transport is created. An unselected request must stay on its
	// existing off path, even when it could not satisfy the scoped pilot.
	// Do not parallelize: the fixture restores process-wide quota/count settings.
	for _, global := range []string{"", "off"} {
		for _, scope := range []struct {
			name, config string
			id           int
			selected     bool
		}{
			{"matched", "7:chat", 7, true},
			{"different_account", "7:chat", 8, false},
			{"different_protocol", "7:responses", 7, false},
			{"not_configured", "", 7, false},
		} {
			for _, requestCase := range []string{"nil_dto", "unsupported_dto", "count_token_disabled"} {
				t.Run(global+"/"+scope.name+"/"+requestCase, func(t *testing.T) {
					scopedReservationConfigFixture(t, scope.config)
					outputReservationTestMode(t, global)
					scopedReservationRequestFixture(t, scope.id, scope.id, func(c *gin.Context, info *relaycommon.RelayInfo) {
						switch requestCase {
						case "nil_dto":
							info.Request = nil
						case "unsupported_dto":
							info.Request = &dto.ImageRequest{}
						case "count_token_disabled":
							constant.CountToken = false
						}
						priceBefore := info.PriceData
						snapshotBefore := *info.TieredBillingSnapshot
						apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20})
						require.Nil(t, info.Billing)
						require.False(t, info.ForcePreConsume)
						require.Equal(t, priceBefore, info.PriceData)
						require.Equal(t, snapshotBefore, *info.TieredBillingSnapshot)
						require.Zero(t, info.FinalPreConsumedQuota)
						if !scope.selected {
							require.Nil(t, apiErr)
							require.Nil(t, info.OutputReservation)
							return
						}
						require.NotNil(t, apiErr)
						require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
						require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
						require.True(t, types.IsSkipRetryError(apiErr))
						if requestCase == "count_token_disabled" {
							require.NotNil(t, info.OutputReservation)
							require.Equal(t, "enforce", info.OutputReservation.Mode)
							require.Equal(t, "input_estimation_disabled", info.OutputReservation.Status)
							require.Zero(t, info.OutputReservation.EstimatedQuota)
						} else {
							require.Nil(t, info.OutputReservation)
						}
					})
				})
			}
		}
	}
}
