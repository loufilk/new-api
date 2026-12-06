package service

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestScopedTextReservationWireModelRequiresOneCanonicalKey(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"model":"gpt-4"}`, true},
		{`{"other":{"model":"nested"},"\u006dodel":"gpt-4"}`, true},
		{`{"model":"gpt-4","model":"gpt-4"}`, false},
		{`{"model":"higher-price","\u006dodel":"gpt-4"}`, false},
		{`{"model":"gpt-4","MoDeL":"higher-price"}`, false},
		{`{"MODEL":"gpt-4"}`, false},
		{`{"model":"GPT-4"}`, false},
		{`{"model":"gpt-4 "}`, false},
		{`{"model":null}`, false},
		{`{"model":123}`, false},
		{`{"model":""}`, false},
		{`{"other":{"model":"gpt-4"}}`, false},
		{`{"model":"gpt-4"} {}`, false},
		{`["model","gpt-4"]`, false},
	} {
		require.Equal(t, tc.ok, scopedTextWireModelMatches([]byte(tc.body), "gpt-4"), tc.body)
	}
}

func TestScopedTextReservationRejectsUnprovenTariffBeforeHold(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	for _, tc := range []struct {
		name   string
		change func(*relaycommon.RelayInfo)
	}{
		{"virtual billing alias", func(info *relaycommon.RelayInfo) {
			info.BillingModelName = "private-tariff-marker"
			info.TieredBillingSnapshot.ModelName = info.BillingModelName
		}},
		{"price snapshot mismatches billed name", func(info *relaycommon.RelayInfo) {
			info.TieredBillingSnapshot.ModelName = "private-tariff-marker"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
				tc.change(info)
				for range 2 {
					apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20})
					require.NotNil(t, apiErr)
					require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
					require.True(t, types.IsSkipRetryError(apiErr))
					require.Contains(t, apiErr.Error(), unverifiedScopedTextModelTariff)
					require.NotContains(t, apiErr.Error(), "private-tariff-marker")
					require.Nil(t, info.OutputReservation, "failed prepare cannot leave an unbound reservation")
					require.Nil(t, info.Billing)
					require.False(t, info.ForcePreConsume)
				}
			})
		})
	}
}

func TestScopedTextReservationWireModelPinsTariffAndAttempt(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	for _, tc := range []struct {
		name, wire string
		change     func(*gin.Context, *relaycommon.RelayInfo)
	}{
		{"override model", strings.Replace(scopedReservationPlainWire, `"gpt-4"`, `"private-tariff-marker"`, 1), nil},
		{"ambiguous duplicate", strings.Replace(scopedReservationPlainWire, `"model":"gpt-4"`, `"model":"private-tariff-marker","model":"gpt-4"`, 1), nil},
		{"body unchanged but selected route model mapped", scopedReservationPlainWire, func(_ *gin.Context, info *relaycommon.RelayInfo) {
			info.UpstreamModelName = "private-tariff-marker"
			info.IsModelMapped = true
		}},
		{"retry maps both wire and selection away from posted tariff", strings.Replace(scopedReservationPlainWire, `"gpt-4"`, `"private-tariff-marker"`, 1), func(_ *gin.Context, info *relaycommon.RelayInfo) {
			info.UpstreamModelName = "private-tariff-marker"
			info.IsModelMapped = true
		}},
		{"tariff changes after quote", scopedReservationPlainWire, func(_ *gin.Context, info *relaycommon.RelayInfo) {
			info.BillingModelName = "private-tariff-marker"
		}},
		{"tiered snapshot replaced after quote", scopedReservationPlainWire, func(_ *gin.Context, info *relaycommon.RelayInfo) {
			copied := *info.TieredBillingSnapshot
			info.TieredBillingSnapshot = &copied
		}},
		{"mismatched attempt metadata", scopedReservationPlainWire, func(c *gin.Context, _ *relaycommon.RelayInfo) {
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
		}},
		{"missing trusted route", scopedReservationPlainWire, func(_ *gin.Context, info *relaycommon.RelayInfo) {
			info.ChannelMeta = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				// Positive control before changing the same request for its retry.
				require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, scopedReservationPlainWire), info))
				require.Equal(t, 1, hold.calls)
				require.Equal(t, 200, hold.held)
				info.RetryIndex++
				if tc.change != nil {
					tc.change(c, info)
				}
				req := scopedReservationWireRequest(t, tc.wire)
				apiErr := ValidateTextOutputReservationHTTP(c, req, info)
				require.NotNil(t, apiErr)
				require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				require.True(t, types.IsSkipRetryError(apiErr))
				wantReason := unverifiedScopedTextModelTariff
				if tc.name == "ambiguous duplicate" {
					wantReason = "unsupported_payload" // JSON ambiguity is refused before tariff lookup.
				}
				require.Equal(t, wantReason, info.OutputReservation.Status)
				require.NotContains(t, apiErr.Error(), "private-tariff-marker")
				require.Equal(t, 1, hold.calls)
				require.Equal(t, 200, hold.held)
				got, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, tc.wire, string(got))
			})
		})
	}
}

func TestScopedTextReservationWireModelDoesNotChangeGlobalOrOff(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	for _, tc := range []struct {
		mode      string
		caller    int
		wantCalls int
	}{
		{"off", 8, 0},
		{"observe", 7, 0},
		{"enforce", 7, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			outputReservationTestMode(t, tc.mode)
			scopedReservationRequestFixture(t, tc.caller, tc.caller, func(c *gin.Context, info *relaycommon.RelayInfo) {
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				otherWire := strings.Replace(scopedReservationPlainWire, `"gpt-4"`, `"other-legacy-model"`, 1)
				require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, otherWire), info))
				require.Equal(t, tc.wantCalls, hold.calls)
			})
		})
	}
}

func TestScopedTextReservationRequiresIntactPrepareBinding(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	for _, tc := range []struct {
		name   string
		change func(*gin.Context, *relaycommon.RelayInfo) *relaycommon.RelayInfo
	}{
		{"wrong marker type", func(c *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			c.Set(scopedTextReservationStateKey, info.OutputReservation)
			return info
		}},
		{"zero typed marker", func(c *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			c.Set(scopedTextReservationStateKey, scopedTextReservationBinding{})
			return info
		}},
		{"missing request state", func(_ *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			info.OutputReservation = nil
			return info
		}},
		{"replaced state", func(_ *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			copy := *info.OutputReservation
			info.OutputReservation = &copy
			return info
		}},
		{"downgraded to observe", func(_ *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			info.OutputReservation.Mode = "observe"
			return info
		}},
		{"downgraded to off", func(_ *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			info.OutputReservation.Mode = "off"
			return info
		}},
		{"broken caller passes nil info", func(_ *gin.Context, _ *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			return nil
		}},
		{"missing marker even after global mode changes", func(c *gin.Context, info *relaycommon.RelayInfo) *relaycommon.RelayInfo {
			delete(c.Keys, scopedTextReservationStateKey) // no concurrent handler uses this fixture
			operation_setting.GetQuotaSetting().OutputReserveMode = "enforce"
			return info
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outputReservationTestMode(t, "off")
			scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
				meta := &types.TokenCountMeta{MaxTokens: 20}
				require.Nil(t, PrepareTextOutputReservation(c, info, meta))
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				info = tc.change(c, info)
				for _, err := range []*types.NewAPIError{
					PrepareTextOutputReservation(c, info, meta),
					CheckTextOutputReservationTransport(c, info),
					ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, scopedReservationPlainWire), info),
				} {
					require.NotNil(t, err)
					require.Equal(t, http.StatusBadRequest, err.StatusCode)
					require.Contains(t, err.Error(), invalidScopedTextReservationBinding)
					require.True(t, types.IsSkipRetryError(err))
				}
				require.Zero(t, hold.calls)
			})
		})
	}
}

func TestScopedTextReservationPreservesLegitimateGlobalStateAcrossModeChange(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "enforce")
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		meta := &types.TokenCountMeta{MaxTokens: 20}
		require.Nil(t, PrepareTextOutputReservation(c, info, meta))
		hold := &outputReservationStub{held: 20}
		info.Billing = hold
		operation_setting.GetQuotaSetting().OutputReserveMode = "off"
		require.Nil(t, PrepareTextOutputReservation(c, info, meta))
		require.Nil(t, CheckTextOutputReservationTransport(c, info))
		otherWire := strings.Replace(scopedReservationPlainWire, `"gpt-4"`, `"other-legacy-model"`, 1)
		require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, otherWire), info))
		require.Equal(t, 1, hold.calls)
	})
}

func TestScopedTextReservationBindingChecksTolerateNilContext(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	meta := &types.TokenCountMeta{MaxTokens: 20}
	require.Nil(t, PrepareTextOutputReservation(nil, nil, meta))
	require.Nil(t, CheckTextOutputReservationTransport(nil, nil))
	require.Nil(t, ValidateTextOutputReservationHTTP(nil, nil, nil))
	info := &relaycommon.RelayInfo{OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce"}}
	for _, err := range []*types.NewAPIError{
		PrepareTextOutputReservation(nil, info, meta),
		CheckTextOutputReservationTransport(nil, info),
		ValidateTextOutputReservationHTTP(nil, nil, info),
	} {
		require.NotNil(t, err)
		require.True(t, types.IsSkipRetryError(err))
	}
}
