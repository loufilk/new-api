package billingexpr

import (
	"fmt"
	"github.com/expr-lang/expr/ast"
	"math"
)

// ReservationUpperBound bounds supported non-negative fee arithmetic over
// estimated input and capped output. It is not measured usage or a charge.
func ReservationUpperBound(expression string, inputEstimate, outputLimit int) (float64, error) {
	if inputEstimate < 0 || outputLimit < 0 {
		return 0, fmt.Errorf("negative reservation token bound")
	}
	entry, err := compileEntryFromCacheByHash(expression, ExprHashString(expression))
	if err != nil {
		return 0, err
	}
	v, err := reservationRange(entry.reservationTree, float64(inputEstimate), float64(outputLimit))
	return v.hi, err
}

type reservationInterval struct{ lo, hi float64 }

func checkedReservationRange(lo, hi float64) (reservationInterval, error) {
	if lo < 0 || hi < lo || math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return reservationInterval{}, fmt.Errorf("unsupported negative or non-finite reservation expression")
	}
	return reservationInterval{lo, hi}, nil
}
func reservationRange(node ast.Node, input, output float64) (reservationInterval, error) {
	fail := func() (reservationInterval, error) {
		return reservationInterval{}, fmt.Errorf("unsupported reservation expression node %T", node)
	}
	switch n := node.(type) {
	case *ast.IntegerNode:
		return checkedReservationRange(float64(n.Value), float64(n.Value))
	case *ast.FloatNode:
		return checkedReservationRange(n.Value, n.Value)
	case *ast.IdentifierNode:
		switch n.Value {
		case "p", "cc":
			return checkedReservationRange(0, 2*input)
		case "len", "cr", "cc1h", "cc12h", "img", "img_cr", "ai":
			return checkedReservationRange(0, input)
		case "c", "img_o", "ao":
			return checkedReservationRange(0, output)
		}
	case *ast.UnaryNode:
		if n.Operator == "+" {
			return reservationRange(n.Node, input, output)
		}
	case *ast.BinaryNode:
		a, e := reservationRange(n.Left, input, output)
		if e != nil {
			return a, e
		}
		b, e := reservationRange(n.Right, input, output)
		if e != nil {
			return b, e
		}
		switch n.Operator {
		case "+":
			return checkedReservationRange(a.lo+b.lo, a.hi+b.hi)
		case "*":
			return checkedReservationRange(a.lo*b.lo, a.hi*b.hi)
		case "/":
			if b.lo > 0 {
				return checkedReservationRange(a.lo/b.hi, a.hi/b.lo)
			}
		}
	case *ast.ConditionalNode:
		a, e := reservationRange(n.Exp1, input, output)
		if e != nil {
			return a, e
		}
		b, e := reservationRange(n.Exp2, input, output)
		if e != nil {
			return b, e
		}
		return checkedReservationRange(math.Min(a.lo, b.lo), math.Max(a.hi, b.hi))
	case *ast.BuiltinNode:
		switch n.Name {
		case "min", "max", "ceil", "floor", "abs":
			return reservationRange(&ast.CallNode{Callee: &ast.IdentifierNode{Value: n.Name}, Arguments: n.Arguments}, input, output)
		}
	case *ast.CallNode:
		name, ok := n.Callee.(*ast.IdentifierNode)
		if !ok {
			return fail()
		}
		if name.Value == "tier" && len(n.Arguments) == 2 {
			return reservationRange(n.Arguments[1], input, output)
		}
		switch len(n.Arguments) {
		case 1:
			a, e := reservationRange(n.Arguments[0], input, output)
			if e != nil {
				return a, e
			}
			switch name.Value {
			case "fixed":
				return checkedReservationRange(a.lo*1e6, a.hi*1e6)
			case "ceil":
				return checkedReservationRange(math.Ceil(a.lo), math.Ceil(a.hi))
			case "floor":
				return checkedReservationRange(math.Floor(a.lo), math.Floor(a.hi))
			case "abs":
				return a, nil
			}
		case 2:
			if name.Value != "min" && name.Value != "max" {
				return fail()
			}
			a, e := reservationRange(n.Arguments[0], input, output)
			if e != nil {
				return a, e
			}
			b, e := reservationRange(n.Arguments[1], input, output)
			if e != nil {
				return b, e
			}
			if name.Value == "min" {
				return checkedReservationRange(math.Min(a.lo, b.lo), math.Min(a.hi, b.hi))
			}
			return checkedReservationRange(math.Max(a.lo, b.lo), math.Max(a.hi, b.hi))
		}
	}
	return fail()
}
