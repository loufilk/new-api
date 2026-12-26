package billingexpr

import (
	"math"
	"strings"

	"github.com/expr-lang/expr/ast"
)

// DisplayQuote is a read-only description of one coherent price tier. The
// billing engine never consumes this structure or the viewer's group rate.
type DisplayQuote struct {
	Kind        string             `json:"kind"`
	From        bool               `json:"from"`
	Condition   string             `json:"condition"`
	Base        map[string]float64 `json:"base"`
	LowestRatio float64            `json:"lowest_ratio"`
}

var displayTokenNames = map[string]string{
	"p": "input", "c": "output", "cr": "cache_read", "cc": "cache_write",
	"cc1h": "cache_write_1h", "cc12h": "cache_write_12h", "img": "image_input",
	"img_cr": "image_cache_read", "img_o": "image_output", "ai": "audio_input", "ao": "audio_output",
}

// DisplayPrice reads the original, immutable syntax tree. A syntactically
// invalid tariff has no quote. A valid but non-linear tariff has a rule,
// never a fabricated zero or a sample evaluated at an arbitrary length.
func DisplayPrice(expression string) *DisplayQuote {
	entry, err := compileEntryFromCacheByHash(expression, ExprHashString(expression))
	if err != nil {
		return nil
	}
	q, ok := displayPriceTree(entry.reservationTree)
	if !ok || q.Kind == "" {
		return &DisplayQuote{Kind: "rule"}
	}
	for _, price := range q.Base {
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
			return nil
		}
	}
	return &q
}

// displayCondition resolves request-only conditions against a missing body
// and empty headers. Length, time, and task enums have multiple possible
// values. Unsupported predicates must not silently choose the cheaper branch.
func displayCondition(n ast.Node) (value, variable, ok bool) {
	switch c := n.(type) {
	case *ast.BoolNode:
		return c.Value, false, true
	case *ast.UnaryNode:
		if c.Operator == "!" || c.Operator == "not" {
			v, d, ok := displayCondition(c.Node)
			return !v, d, ok
		}
	case *ast.CallNode:
		id, _ := c.Callee.(*ast.IdentifierNode)
		if id != nil && id.Value == "u" {
			return false, true, true
		}
		if id != nil && id.Value == "has" && len(c.Arguments) == 2 {
			_, known := emptyRequestValue(c.Arguments[0])
			return false, false, known
		}
	case *ast.BinaryNode:
		switch c.Operator {
		case "&&", "and", "||", "or":
			l, lv, lok := displayCondition(c.Left)
			r, rv, rok := displayCondition(c.Right)
			if !lok || !rok {
				return false, false, false
			}
			or := c.Operator == "||" || c.Operator == "or"
			if !lv && l == or || !rv && r == or {
				return or, false, true
			}
			return !or, lv || rv, true
		case "==", "!=", "<", ">", "<=", ">=":
			a, ka := emptyRequestValue(c.Left)
			b, kb := emptyRequestValue(c.Right)
			if ka && kb && (c.Operator == "==" || c.Operator == "!=") {
				return (a == b) == (c.Operator == "=="), false, true
			}
			for _, node := range []ast.Node{c.Left, c.Right} {
				if id, ok := node.(*ast.IdentifierNode); ok && id.Value == "len" {
					return false, true, true
				}
				if call, ok := node.(*ast.CallNode); ok {
					if name, ok := call.Callee.(*ast.IdentifierNode); ok {
						switch name.Value {
						case "hour", "minute", "weekday", "month", "day", "u":
							return false, true, true
						}
					}
				}
			}
		}
	}
	return false, false, false
}

func emptyRequestValue(n ast.Node) (any, bool) {
	switch v := n.(type) {
	case *ast.CallNode:
		if id, ok := v.Callee.(*ast.IdentifierNode); ok {
			switch id.Value {
			case "param":
				return nil, true
			case "header":
				return "", true
			}
		}
	case *ast.StringNode:
		return v.Value, true
	case *ast.BoolNode:
		return v.Value, true
	case *ast.NilNode:
		return nil, true
	}
	v, ok := requestRuleNumber(n)
	return v, ok
}

// A scalar has no kind until combined with a billable unit. Every map
// below belongs to this traversal, never to the shared program cache.
func displayPriceTree(node ast.Node) (DisplayQuote, bool) {
	if amount, ok := requestRuleNumber(node); ok {
		return DisplayQuote{Base: map[string]float64{"": amount}}, true
	}
	switch n := node.(type) {
	case *ast.IdentifierNode:
		if name, ok := displayTokenNames[n.Value]; ok {
			return DisplayQuote{Kind: "token", Base: map[string]float64{name: 1}}, true
		}
		if n.Value == "image_count" {
			return DisplayQuote{Base: map[string]float64{"": 1}, From: true}, true
		}
	case *ast.CallNode:
		id, ok := n.Callee.(*ast.IdentifierNode)
		if !ok {
			break
		}
		switch id.Value {
		case "tier":
			if len(n.Arguments) != 2 {
				break
			}
			name, ok := n.Arguments[0].(*ast.StringNode)
			if !ok {
				break
			}
			q, ok := displayPriceTree(n.Arguments[1])
			q.Condition = name.Value
			return q, ok
		case "fixed":
			if len(n.Arguments) != 1 {
				break
			}
			price, ok := requestRuleNumber(n.Arguments[0])
			return DisplayQuote{Kind: "call", Base: map[string]float64{"call": price}}, ok
		case "u":
			if len(n.Arguments) != 1 {
				break
			}
			name, ok := n.Arguments[0].(*ast.StringNode)
			if !ok || name.Value != "seconds" && name.Value != "input_video_seconds" {
				break
			}
			return DisplayQuote{Kind: "second", Base: map[string]float64{strings.TrimSuffix(name.Value, "s"): 1}}, true
		}
	case *ast.ConditionalNode:
		value, variable, ok := displayCondition(n.Cond)
		if !ok {
			break
		}
		if !variable {
			selected := n.Exp2
			if value {
				selected = n.Exp1
			}
			return displayPriceTree(selected)
		}
		left, lok := displayPriceTree(n.Exp1)
		right, rok := displayPriceTree(n.Exp2)
		if !lok || !rok || left.Kind != right.Kind || len(left.Base) != len(right.Base) {
			break
		}
		for key := range left.Base {
			if _, ok := right.Base[key]; !ok {
				return DisplayQuote{}, false
			}
		}
		for _, key := range []string{"", "input", "output", "cache_read", "cache_write", "call", "second"} {
			if right.Base[key] != left.Base[key] {
				if right.Base[key] < left.Base[key] {
					left = right
				}
				break
			}
		}
		left.From = true
		return left, true
	case *ast.BinaryNode:
		a, aok := displayPriceTree(n.Left)
		b, bok := displayPriceTree(n.Right)
		if !aok || !bok {
			return DisplayQuote{}, false
		}
		switch n.Operator {
		case "+":
			if a.Kind != b.Kind || a.Condition != b.Condition {
				return DisplayQuote{}, false
			}
			for k, v := range b.Base {
				a.Base[k] += v
			}
		case "*", "/":
			if n.Operator == "*" && a.Kind == "" && b.Kind != "" {
				a, b = b, a
			}
			if b.Kind != "" {
				return DisplayQuote{}, false
			}
			factor := b.Base[""]
			if n.Operator == "/" {
				if factor <= 0 {
					return DisplayQuote{}, false
				}
				factor = 1 / factor
			}
			for k, v := range a.Base {
				a.Base[k] = v * factor
			}
		default:
			return DisplayQuote{}, false
		}
		a.From = a.From || b.From
		return a, true
	}
	return DisplayQuote{}, false
}
