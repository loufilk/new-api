package billingexpr

import (
	"fmt"
	"math"

	"github.com/expr-lang/expr/ast"
)

// UsesFixedPricing includes unselected branches, even when compilation later
// optimizes them away. Hosts use it to reject unsupported billing entrances.
func UsesFixedPricing(expression string) bool {
	return UsesFixedPricingByHash(expression, ExprHashString(expression))
}

// UsesFixedPricingByHash avoids hashing an expression already in a snapshot.
func UsesFixedPricingByHash(expression, hash string) bool {
	entry, err := compileEntryFromCacheByHash(expression, hash)
	return err == nil && entry.fixedPricing
}

// IsUnconditionalFixedRequestPrice proves a single literal fixed request
// tariff on the original tree. Do not use zero-filled token fields to select
// a leaf, or trust a cached program under a mismatched expression digest.
func IsUnconditionalFixedRequestPrice(expression, hash string) bool {
	if hash == "" || ExprHashString(expression) != hash {
		return false
	}
	entry, err := compileEntryFromCacheByHash(expression, hash)
	if err != nil || !entry.fixedPricing {
		return false
	}
	tier, ok := entry.reservationTree.(*ast.CallNode)
	if !ok || len(tier.Arguments) != 2 {
		return false
	}
	tierName, ok := tier.Callee.(*ast.IdentifierNode)
	if !ok || tierName.Value != "tier" {
		return false
	}
	if _, ok := tier.Arguments[0].(*ast.StringNode); !ok {
		return false
	}
	price, ok := tier.Arguments[1].(*ast.CallNode)
	if !ok || len(price.Arguments) != 1 {
		return false
	}
	name, ok := price.Callee.(*ast.IdentifierNode)
	return ok && name.Value == "fixed" // compileEntry already validates the literal amount.
}

// CanPriceFromReportedOpenAITokens conservatively checks the dependencies
// before a failed request evaluates its tariff. The booleans describe known
// wire dimensions, not estimates passed to the runtime as zeros.
func CanPriceFromReportedOpenAITokens(expression, hash string, promptKnown, completionKnown bool) bool {
	if hash == "" || ExprHashString(expression) != hash {
		return false
	}
	entry, err := compileEntryFromCacheByHash(expression, hash)
	if err != nil {
		return false
	}
	usedKnownBucket := false
	unproved := ast.Find(entry.reservationTree, func(node ast.Node) bool {
		id, ok := node.(*ast.IdentifierNode)
		if !ok {
			return false
		}
		switch id.Value {
		case "p":
			usedKnownBucket = true
			return !promptKnown
		case "c":
			usedKnownBucket = true
			return !completionKnown
		case "tier", "fixed", "min", "max", "abs", "ceil", "floor":
			return false
		default:
			return true // time, metadata, cache, modalities, or unproved inputs
		}
	})
	return usedKnownBucket && unproved == nil
}

func containsPricingMarker(node ast.Node) bool {
	return ast.Find(node, func(part ast.Node) bool {
		identifier, ok := part.(*ast.IdentifierNode)
		return ok && (identifier.Value == "tier" || identifier.Value == "fixed")
	}) != nil
}

func isRequestPriceMultiplier(node ast.Node) bool {
	if identifier, ok := node.(*ast.IdentifierNode); ok && identifier.Value == "image_count" {
		return true
	}
	conditional, ok := node.(*ast.ConditionalNode)
	if !ok || !usesRequestProbe(conditional.Cond) || containsPricingMarker(conditional.Cond) {
		return false
	}
	multiplier, multiplierOK := requestRuleNumber(conditional.Exp1)
	fallback, fallbackOK := requestRuleNumber(conditional.Exp2)
	return multiplierOK && fallbackOK && fallback == 1 && multiplier >= 0 && !math.IsNaN(multiplier) && !math.IsInf(multiplier, 0)
}

// validateFixedPricingTree enforces one pricing leaf per execution. Without
// this invariant, adding two tiers or multiplying a fixed price by tokens
// would make both the request charge and its billing-unit trace ambiguous.
func validateFixedPricingTree(node ast.Node) error {
	switch part := node.(type) {
	case *ast.ConditionalNode:
		if containsPricingMarker(part.Cond) {
			break
		}
		if err := validateFixedPricingTree(part.Exp1); err != nil {
			return err
		}
		return validateFixedPricingTree(part.Exp2)
	case *ast.BinaryNode:
		if part.Operator != "*" {
			break
		}
		if isRequestPriceMultiplier(part.Right) {
			return validateFixedPricingTree(part.Left)
		}
		if isRequestPriceMultiplier(part.Left) {
			return validateFixedPricingTree(part.Right)
		}
	case *ast.CallNode:
		callee, ok := part.Callee.(*ast.IdentifierNode)
		if !ok || callee.Value != "tier" || len(part.Arguments) != 2 || containsPricingMarker(part.Arguments[0]) {
			break
		}
		price := part.Arguments[1]
		fixed, ok := price.(*ast.CallNode)
		if ok {
			function, direct := fixed.Callee.(*ast.IdentifierNode)
			if direct && function.Value == "fixed" && len(fixed.Arguments) == 1 {
				amount, literal := requestRuleNumber(fixed.Arguments[0])
				if literal && amount >= 0 && !math.IsNaN(amount) && !math.IsInf(amount*1_000_000, 0) {
					return nil
				}
				return fmt.Errorf("fixed price must be a finite, non-negative numeric literal with a finite v1 value")
			}
		}
		if !containsPricingMarker(price) {
			return nil
		}
	}
	return fmt.Errorf("fixed pricing requires tier(name, fixed(amount)) leaves, conditional tiers and request multipliers; token and fixed charges cannot be combined in one leaf")
}
