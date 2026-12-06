package service

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// Compare the reservation to the existing settlement calculator: overlapping
// cache reads/writes and request multipliers must be funded before dispatch.
func TestTextOutputReservationBudgetCoversSettledUsage(t *testing.T) {
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1000
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
	for _, tc := range []struct {
		name       string
		details    dto.InputTokenDetails
		multiplier float64
		fixed      bool
		wantActual int
	}{
		{"plain text", dto.InputTokenDetails{}, 1, false, 120},
		{"overlapping cache read and write", dto.InputTokenDetails{CachedTokens: 100, CacheWriteTokens: 100}, 1, false, 245},
		{"overlapping long cache write", dto.InputTokenDetails{CachedTokens: 100, CacheWriteTokens: 100, CacheWriteTokensDetails: &dto.CacheWriteTokenDetails{TTL12hTokens: 100}}, 1, false, 370},
		{"legacy request multiplier", dto.InputTokenDetails{}, 4, false, 480},
		{"legacy fixed request multiplier", dto.InputTokenDetails{}, 4, true, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testGinContext(t)
			info := &relaycommon.RelayInfo{
				OriginModelName: "gpt-reservation-fixture", RelayFormat: types.RelayFormatOpenAI,
				OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce", InputMultiplier: 1},
				PriceData: hosttypes.PriceData{
					UsePrice: tc.fixed, ModelPrice: .25, ModelRatio: 1, CompletionRatio: 1,
					CacheRatio: 1, CacheCreationRatio: 1.25, CacheCreation5mRatio: 1.25,
					CacheCreation1hRatio: 2, CacheCreation12hRatio: 2.5,
					GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
				},
			}
			info.PriceData.AddOtherRatio("request", tc.multiplier)
			reserved, _, err := textReservationQuote(info, 100, 20)
			require.NoError(t, err)
			usage := &dto.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, PromptTokensDetails: tc.details}
			actual := calculateTextQuotaSummary(c, info, usage)
			require.Equal(t, tc.wantActual, actual.Quota)
			require.GreaterOrEqual(t, reserved, actual.Quota, "the same bounded usage must fit the hold")
		})
	}
}

func TestTextOutputReservationBudgetRejectsInvalidCoefficients(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*hosttypes.PriceData)
	}{
		{"negative completion cannot offset input", func(p *hosttypes.PriceData) { p.CompletionRatio = -1 }},
		{"negative cache cannot offset ordinary input", func(p *hosttypes.PriceData) { p.CacheRatio = -1 }},
		{"negative group", func(p *hosttypes.PriceData) { p.GroupRatioInfo.GroupRatio = -1 }},
		{"infinite cache coefficient", func(p *hosttypes.PriceData) { p.CacheCreationRatio = math.Inf(1) }},
		{"nonfinite completion", func(p *hosttypes.PriceData) { p.CompletionRatio = math.NaN() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce", InputMultiplier: 1},
				PriceData:         hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			}
			tc.edit(&info.PriceData)
			_, _, err := textReservationQuote(info, 1000, 1)
			require.Error(t, err)
		})
	}
}
