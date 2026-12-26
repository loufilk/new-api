package model

import (
	"math"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
)

// CatalogDisplayPrice is evaluated only on the viewer's authorized groups.
// Never mutate a row or nested map in the shared catalogue.
func (p Pricing) CatalogDisplayPrice(ratios map[string]float64) *billingexpr.DisplayQuote {
	taskPrice := p.BillingExpr != "" && len(billingexpr.UsedUsageKeys(p.BillingExpr)) > 0
	if p.OrdinaryPriceAvailable != nil && !*p.OrdinaryPriceAvailable && !taskPrice {
		return nil
	}
	lowest := math.Inf(1)
	all := slices.Contains(p.EnableGroup, "all")
	for group, ratio := range ratios {
		if group == "" || group == "auto" || group == "all" || ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			continue
		}
		if !all && !slices.Contains(p.EnableGroup, group) {
			continue
		}
		if !taskPrice && p.ordinaryPriceGroups != nil && !p.ordinaryPriceGroups.Contains(group) && !p.ordinaryPriceGroups.Contains("all") {
			continue
		}
		lowest = min(lowest, ratio)
	}
	if math.IsInf(lowest, 1) {
		return nil
	}
	var quote *billingexpr.DisplayQuote
	switch {
	case taskPrice && len(p.BillingPluginVariants) > 0:
		quote = &billingexpr.DisplayQuote{Kind: "rule"}
	case p.BillingExpr != "" || p.BillingMode == "tiered_expr":
		quote = billingexpr.DisplayPrice(p.BillingExpr)
		if quote == nil {
			return nil
		}
	case p.QuotaType == 1:
		quote = &billingexpr.DisplayQuote{Kind: "call", Base: map[string]float64{"call": p.ModelPrice}}
	case p.QuotaType == 0 && common.QuotaPerUnit > 0 && (p.ModelRatio > 0 || p.OrdinaryPriceAvailable != nil):
		input := p.ModelRatio * 1e6 / common.QuotaPerUnit
		base := map[string]float64{"input": input, "output": input * p.CompletionRatio}
		if p.CacheRatio != nil {
			base["cache_read"] = input * *p.CacheRatio
		}
		if p.CreateCacheRatio != nil {
			base["cache_write"] = input * *p.CreateCacheRatio
		}
		quote = &billingexpr.DisplayQuote{Kind: "token", Base: base}
	default:
		return nil
	}
	for _, v := range quote.Base {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
	}
	quote.LowestRatio = lowest
	return quote
}
