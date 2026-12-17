package console

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestPublicTierStampOnlyObservesAnonymousRowsAndPrices(t *testing.T) {
	aliases := map[string]string{"a": "rate-1", "b": "rate-1", "c": "rate-2"}
	row := model.Pricing{ModelName: "visible", ModelRatio: 3, EnableGroup: []string{"a", "b", "c", "other"}}
	second := model.Pricing{ModelName: "second", EnableGroup: []string{"a"}}
	original := publicTierStamp([]model.Pricing{row, second}, aliases)

	same := model.Pricing{ModelName: "visible", ModelRatio: 3, EnableGroup: []string{"c", "a"}}
	require.Equal(t, original, publicTierStamp([]model.Pricing{
		second, same,
		{ModelName: "not-public", EnableGroup: []string{"other"}},
		{ModelName: "stealth/pixel-canary", EnableGroup: []string{"a"}},
	}, aliases))
	require.Equal(t, []string{"a", "b", "c", "other"}, row.EnableGroup)
	same.ModelRatio = 4
	require.NotEqual(t, original, publicTierStamp([]model.Pricing{same, second}, aliases))
}

func TestPublicTierStampBindsRatesToEachVisibleModel(t *testing.T) {
	rows := []model.Pricing{
		{ModelName: "one", EnableGroup: []string{"a"}},
		{ModelName: "two", EnableGroup: []string{"b"}},
	}
	original := publicTierStamp(rows, map[string]string{"a": "rate-1", "b": "rate-2"})
	require.NotEqual(t, original, publicTierStamp(rows, map[string]string{"a": "rate-2", "b": "rate-1"}))
	require.NotEqual(t, original, publicTierStamp(rows, map[string]string{"a": "rate-2", "b": "rate-2"}))
	require.NotEqual(t, original, publicTierStamp(rows, map[string]string{"b": "rate-2"}))
}

func TestPublicTierStampCacheDoesNotReuseStaleProjection(t *testing.T) {
	cache := new(publicTierStampCache)
	rows := []model.Pricing{{ModelName: "one", EnableGroup: []string{"a"}}}
	aliases := map[string]string{"a": "rate-1"}
	key := cache.get(rows, aliases)
	require.Equal(t, key, cache.get(rows, map[string]string{"a": "rate-1"}))
	aliases["a"] = "rate-2"
	rateChanged := cache.get(rows, aliases)
	require.NotEqual(t, key, rateChanged)
	next := []model.Pricing{{ModelName: "one", EnableGroup: []string{"a"}, BillingExpr: "p * 3"}}
	require.NotEqual(t, rateChanged, cache.get(next, aliases))
}
