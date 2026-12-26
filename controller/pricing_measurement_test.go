package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/stretchr/testify/require"
)

func TestPricingMeasurementsRequireEnoughSamples(t *testing.T) {
	points := []perfmetrics.SuccessRatePoint{{Samples: 19, SuccessRate: 80, Ts: 10}, {Samples: 20, Ts: 20}}
	summary := pricingSummary(perfmetrics.SummaryAllResult{Models: []perfmetrics.ModelSummary{{ModelName: "example", Summary: perfmetrics.Summary{Samples: 19, SuccessRate: 80}, RecentSuccessSeries: points}}, RecentSuccessSeries: map[string][]perfmetrics.SuccessRatePoint{"example": points}})
	payload, err := common.Marshal(summary)
	require.NoError(t, err)
	require.NotContains(t, string(payload), "80")
	require.NotContains(t, string(payload), "19")
	require.NotContains(t, string(payload), "request_count")
	series, err := common.Marshal(summary["recent_success_series"])
	require.NoError(t, err)
	require.JSONEq(t, `{"example":[{"sample":"low","ts":10,"success_rate":null},{"sample":"enough","ts":20,"success_rate":0}]}`, string(series))
}
