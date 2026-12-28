package model

import (
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// The ordinary chat handler rejects expressions using task facts (u).
// Preserve custom paths and task protocols; this only affects discovery.
func taskPricingExcludesChat(name string, declared map[constant.EndpointType]common.EndpointInfo) bool {
	if path, ok := declared[constant.EndpointTypeOpenAI]; ok {
		chat, _ := common.GetDefaultEndpointInfo(constant.EndpointTypeOpenAI)
		if path != chat {
			return false
		}
	}
	key := billing_setting.ResolveBillingModelName(name)
	if billing_setting.GetBillingMode(key) != billing_setting.BillingModeTieredExpr {
		return false
	}
	expression, ok := billing_setting.GetBillingExpr(key)
	return ok && billingexpr.UsedVars(expression)["u"]
}

func hasConfiguredOrdinaryPrice(modelName string) bool {
	// Relay checks the expression mode first; an unavailable expression never
	// legitimately falls back to a stale ratio or fixed price.
	if billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr {
		expression, ok := billing_setting.GetBillingExpr(modelName)
		if !ok || strings.TrimSpace(expression) == "" {
			return false
		}
		_, err := billingexpr.CompileFromCache(expression)
		return err == nil && !billingexpr.UsedVars(expression)["u"]
	}
	_, fixed := ratio_setting.GetModelPrice(modelName, false)
	// HasConfiguredModelRatio distinguishes an explicitly priced/free model
	// from the generic self-use or per-user opt-in fallback ratio.
	return fixed || ratio_setting.HasConfiguredModelRatio(modelName)
}

// WithOrdinaryPriceScope produces a viewer-specific quote without mutating
// the shared catalogue. An ordinary route in a private group cannot justify
// publishing a base quote to viewers who only have its task route.
func (p Pricing) WithOrdinaryPriceScope(usableGroups map[string]string) Pricing {
	if p.OrdinaryPriceAvailable != nil && *p.OrdinaryPriceAvailable && p.ordinaryPriceGroups != nil {
		visible := visiblePricingGroups(p.ordinaryPriceGroups.Items(), usableGroups)
		if len(visible) == 0 {
			p.OrdinaryPriceAvailable = common.GetPointer(false)
		} else if p.OrdinaryPricing {
			slices.Sort(visible)
			p.OrdinaryPricingGroups = visible
		}
	}
	if p.OrdinaryPriceAvailable != nil && !*p.OrdinaryPriceAvailable {
		p.OrdinaryPricing = false
	}
	if p.providerPriceGroups == nil || len(p.BillingPluginVariants) == 0 {
		return p
	}
	original := p.BillingPluginVariants
	p.BillingPluginVariants = nil
	for _, variant := range original {
		visible := visiblePricingGroups(p.providerPriceGroups[variant.PluginKey], usableGroups)
		if len(visible) == 0 {
			continue
		}
		slices.Sort(visible)
		variant.EnableGroups = visible
		p.BillingPluginVariants = append(p.BillingPluginVariants, variant)
	}
	if len(p.BillingPluginVariants) == 0 && !p.OrdinaryPricing {
		// No sales path in this scope: a retained model-level quote must
		// not be presented as a price for another provider.
		p.BillingMode, p.BillingExpr = "", ""
		p.BillingUsageSchema, p.BillingUsageExamples = nil, nil
		p.ModelPrice, p.ModelRatio, p.CompletionRatio, p.QuotaType = 0, 0, 0, 0
		p.OrdinaryPriceAvailable = common.GetPointer(false)
	}
	return p
}

func visiblePricingGroups(groups []string, usable map[string]string) []string {
	var visible []string
	for _, name := range groups {
		if _, ok := usable[name]; ok || name == "all" {
			visible = append(visible, name)
		}
	}
	return visible
}
