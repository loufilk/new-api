package service

import (
	"errors"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// Keep the pre-existing arithmetic contract where it is still applicable.
// Overlapping cache charges and invalid negative tariffs are covered against
// settlement and explicit refusals in text_output_reservation_budget_test.go.
func TestTextReservationQuotePreservesUnchangedContracts(t *testing.T) {
	priorUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 32
	t.Cleanup(func() { common.QuotaPerUnit = priorUnit })
	for _, tc := range []struct {
		name   string
		input  int
		output int
		edit   func(*relaycommon.RelayInfo)
	}{
		{"legacy ratio and max cache coefficient", 1, 1, nil},
		{"legacy reserve floor", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.QuotaToPreConsume = 11 }},
		{"legacy zero group", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.GroupRatioInfo.GroupRatio = 0 }},
		{"legacy positive group", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.GroupRatioInfo.GroupRatio = 0.25 }},
		{"legacy fixed", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.UsePrice = true }},
		{"legacy multiplier floor", 1, 1, func(r *relaycommon.RelayInfo) { r.OutputReservation.InputMultiplier = 0 }},
		{"legacy nonfinite multiplier", 1, 1, func(r *relaycommon.RelayInfo) { r.OutputReservation.InputMultiplier = math.NaN() }},
		{"legacy negative before-group", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.ModelRatio = -1 }},
		{"legacy nonfinite group", 1, 1, func(r *relaycommon.RelayInfo) { r.PriceData.GroupRatioInfo.GroupRatio = math.Inf(1) }},
		{"legacy overflow and old floor", 1, 1, func(r *relaycommon.RelayInfo) {
			r.PriceData.ModelRatio, r.PriceData.QuotaToPreConsume = float64(common.MaxQuota)+1, 9
		}},
		{"tier precedence over fixed, with captured unit and multiplier", 1, 1, func(r *relaycommon.RelayInfo) {
			r.PriceData.UsePrice = true
			r.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: `fixed(0.125)`, QuotaPerUnit: 32, PreConsumeMultiplier: 1.5}
		}},
		{"tier token expression bounds both branches", 123, 39, func(r *relaycommon.RelayInfo) {
			r.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: `len > 100 ? tier("long", p*5+c*7) : tier("short", p*19+c*3)`, QuotaPerUnit: 500000, PreConsumeMultiplier: 2}
		}},
		{"tier unsupported expression before NaN unit", 1, 1, func(r *relaycommon.RelayInfo) {
			r.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: `p-c`, QuotaPerUnit: math.NaN()}
		}},
		{"tier half-away rounding", 1, 1, func(r *relaycommon.RelayInfo) {
			r.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: `fixed(0.125)`, QuotaPerUnit: 32}
			r.PriceData.GroupRatioInfo.GroupRatio = 0.125
		}},
		{"tier just below half has no legacy minimum", 1, 1, func(r *relaycommon.RelayInfo) {
			r.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: `fixed(0.125)`, QuotaPerUnit: 32}
			r.PriceData.GroupRatioInfo.GroupRatio = math.Nextafter(0.125, 0)
		}},
		{"invalid budget precedes any price/state read", -1, 1, func(r *relaycommon.RelayInfo) { r.OutputReservation = nil }},
		{"overlarge output precedes any price/state read", 1, common.MaxRequestTokens + 1, func(r *relaycommon.RelayInfo) { r.OutputReservation = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				OutputReservation: &relaycommon.OutputReservationState{InputMultiplier: 1.5},
				PriceData: hosttypes.PriceData{
					ModelRatio: .25, CompletionRatio: .5, ModelPrice: .125, CacheRatio: 0,
					CacheCreationRatio: 1.3, CacheCreation5mRatio: 1.4, CacheCreation1hRatio: 1.5, CacheCreation12hRatio: 2,
					GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: .5},
				},
			}
			if tc.edit != nil {
				tc.edit(info)
			}
			wantQuota, wantBefore, wantErr := textReservationQuoteLegacyOracle(info, tc.input, tc.output)
			gotQuota, gotBefore, gotErr := textReservationQuote(info, tc.input, tc.output)
			require.Equal(t, wantQuota, gotQuota)
			require.Equal(t, math.Float64bits(wantBefore), math.Float64bits(gotBefore))
			if wantErr == nil {
				require.NoError(t, gotErr)
			} else {
				require.EqualError(t, gotErr, wantErr.Error())
				var beforeClamp, afterClamp *common.QuotaClamp
				if errors.As(wantErr, &beforeClamp) {
					require.ErrorAs(t, gotErr, &afterClamp)
					require.Equal(t, beforeClamp.Op, afterClamp.Op)
					require.Equal(t, beforeClamp.Kind, afterClamp.Kind)
					require.Equal(t, beforeClamp.Clamped, afterClamp.Clamped)
					require.Equal(t, math.Float64bits(beforeClamp.Original), math.Float64bits(afterClamp.Original))
				}
			}
		})
	}
}

func TestTextReservationScalarArithmeticOrder(t *testing.T) {
	require.Equal(t, 6.0, tieredTextReservationBeforeGroup(125000, 32, 1.5))
	require.Equal(t, 4.0, tieredTextReservationBeforeGroup(125000, 32, .25))
	require.Equal(t, 4.0, fixedTextReservationBeforeGroup(.125, 32))
	require.Equal(t, .875, ratioTextReservationBeforeGroup(1, 1, 2, 1.5, .5, .25))
}

// Exact quote body from c5b77fd (renamed); intentionally not factored. Both
// variants give the compiler the same legacy arithmetic and expose any drift
// in branch priority, group rounding, quota floor or typed errors.
func textReservationQuoteLegacyOracle(info *relaycommon.RelayInfo, input, output int) (int, float64, error) {
	if input < 0 || output <= 0 || output > common.MaxRequestTokens {
		return 0, 0, errors.New("invalid token budget")
	}
	var beforeGroup float64
	if snap := info.TieredBillingSnapshot; snap != nil {
		cost, err := billingexpr.ReservationUpperBound(snap.ExprString, input, output)
		if err != nil {
			return 0, 0, err
		}
		beforeGroup = cost / 1e6 * snap.QuotaPerUnit * max(1, snap.PreConsumeMultiplier)
	} else {
		p := info.PriceData
		if p.UsePrice {
			beforeGroup = p.ModelPrice * common.QuotaPerUnit
		} else {
			inputRatio := max(1, p.CacheRatio, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.CacheCreation12hRatio)
			beforeGroup = (float64(input)*inputRatio*max(1, info.OutputReservation.InputMultiplier) + float64(output)*p.CompletionRatio) * p.ModelRatio
		}
	}
	if beforeGroup < 0 || math.IsNaN(beforeGroup) || math.IsInf(beforeGroup, 0) {
		return 0, 0, errors.New("invalid price bound")
	}
	ratio := info.PriceData.GroupRatioInfo.GroupRatio
	quota, err := common.QuotaRoundStrict(beforeGroup * ratio)
	if err == nil && info.TieredBillingSnapshot == nil && quota == 0 && beforeGroup > 0 && ratio > 0 {
		quota = 1
	}
	return max(quota, info.PriceData.QuotaToPreConsume), beforeGroup, err
}
