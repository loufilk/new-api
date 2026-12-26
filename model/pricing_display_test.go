package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogDisplayPrice(t *testing.T) {
	const sol = `(len <= 272000 ? tier("0_272k", p * 2 + c * 10 + cr * 0.1 + cc * 2.5 + cc12h * 5) : tier("272k_plus", p * 4 + c * 15 + cr * 0.2 + cc * 5 + cc12h * 10)) * (param("service_tier") == "priority" ? 2 : 1) * (param("service_tier") == "fast" ? 2 : 1)`
	const peak = `weekday("UTC") >= 1 && weekday("UTC") <= 5 && ((hour("UTC") >= 1 && hour("UTC") < 4) || (hour("UTC") >= 6 && hour("UTC") < 10)) ? tier("peak", p * 2 + cr * 0.04 + c * 8) : tier("off_peak", p * 1 + cr * 0.02 + c * 4)`
	rates := map[string]float64{"allowed": .08, "expensive": 1, "hidden": .003}
	for _, tc := range []struct {
		expr, kind, cond string
		from             bool
		base             map[string]float64
	}{
		{sol, "token", "0_272k", true, map[string]float64{"input": 2, "output": 10, "cache_read": .1, "cache_write": 2.5, "cache_write_12h": 5}},
		{peak, "token", "off_peak", true, map[string]float64{"input": 1, "output": 4, "cache_read": .02}},
		{`(tier("standard", p * 4 + cr * 0.2 + cc * 5 + cc1h * 8 + c * 20)) * (param("service_tier") == "priority" ? 2 : 1) * (param("speed") == "fast" ? 2 : 1) * (param("inference_geo") == "us" ? 1.1 : 1)`, "token", "standard", false, map[string]float64{"input": 4, "output": 20, "cache_read": .2, "cache_write": 5, "cache_write_1h": 8}},
		{`v1:tier("base", p*5+c*2)*(param("class") != "free" ? 2 : 1)`, "token", "base", false, map[string]float64{"input": 10, "output": 4}},
		{`tier("base",fixed(0.05))`, "call", "base", false, map[string]float64{"call": .05}},
		{`tier("image",fixed(0.65))*image_count`, "call", "image", true, map[string]float64{"call": .65}},
		{`u("resolution") == "720p" ? tier("720p", u("seconds") * 0.715) : tier("1080p", u("seconds") * 2.09)`, "second", "720p", true, map[string]float64{"second": .715}},
		{`tier("base",u("seconds")*0.11)`, "second", "base", false, map[string]float64{"second": .11}},
		{`tier("base",p*c)`, "rule", "", false, nil},
		{`tier("free",fixed(0))`, "call", "free", false, map[string]float64{"call": 0}},
	} {
		t.Run(tc.cond, func(t *testing.T) {
			row := Pricing{BillingExpr: tc.expr, EnableGroup: []string{"expensive", "allowed"}}
			require.Equal(t, &billingexpr.DisplayQuote{Kind: tc.kind, Condition: tc.cond, From: tc.from, Base: tc.base, LowestRatio: .08}, row.CatalogDisplayPrice(rates))
			assert.Nil(t, row.CatalogDisplayPrice(map[string]float64{"hidden": .003}))
		})
	}
	p := Pricing{BillingExpr: sol, EnableGroup: []string{"allowed"}, OrdinaryPriceAvailable: common.GetPointer(false)}
	assert.Nil(t, p.CatalogDisplayPrice(rates))
	p.OrdinaryPriceAvailable = nil
	p.BillingExpr = "bad("
	assert.Nil(t, p.CatalogDisplayPrice(rates))
	actual, trace, err := billingexpr.RunExprWithRequest(sol, billingexpr.TokenParams{P: 100, Len: 100}, billingexpr.RequestInput{Body: []byte(`{"service_tier":"priority"}`)})
	require.NoError(t, err)
	assert.Equal(t, 400., actual)
	assert.Equal(t, "0_272k", trace.MatchedTier)
}
