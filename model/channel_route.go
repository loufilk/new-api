package model

import (
	"cmp"
	"math/bits"
	"math/rand/v2"
	"slices"
	"sort"
)

// PostgreSQL weights fit a bigint individually, but their sum can exceed 64 bits.
type routeWeight struct{ hi, lo uint64 }

func (w routeWeight) add(value uint64) routeWeight {
	lo, carry := bits.Add64(w.lo, value, 0)
	return routeWeight{w.hi + carry, lo}
}

func (w routeWeight) draw() routeWeight {
	if w.hi == 0 {
		return routeWeight{lo: rand.Uint64N(w.lo)}
	}
	// Reject the unused part of the last row to keep every ticket equiprobable.
	for {
		v := routeWeight{rand.Uint64N(w.hi + 1), rand.Uint64()}
		if v.less(w) {
			return v
		}
	}
}

func (w routeWeight) less(other routeWeight) bool {
	return w.hi < other.hi || w.hi == other.hi && w.lo < other.lo
}

type channelRoute struct {
	id       int
	priority int64
	weight   routeWeight
}

type channelRouteTable struct {
	routes []channelRoute
	starts []int
}

// The table owns routes. Sorting is stable so equal priorities preserve the
// caller's candidate order. Each tier has its own cumulative weight sequence.
func compileChannelRoutes(routes []channelRoute, bonus uint64) channelRouteTable {
	slices.SortStableFunc(routes, func(a, b channelRoute) int { return cmp.Compare(b.priority, a.priority) })
	var sum routeWeight
	table := channelRouteTable{routes: routes}
	for i := range routes {
		if i == 0 || routes[i-1].priority != routes[i].priority {
			table.starts = append(table.starts, i)
			sum = routeWeight{}
		}
		sum = sum.add(routes[i].weight.lo).add(bonus)
		routes[i].weight = sum
	}
	table.starts = append(table.starts, len(routes))
	return table
}

func (t channelRouteTable) pick(retry int) int {
	index := min(max(0, retry), len(t.starts)-2)
	tier := t.routes[t.starts[index]:t.starts[index+1]]
	if len(tier) == 1 {
		return tier[0].id
	}
	total := tier[len(tier)-1].weight
	if total == (routeWeight{}) {
		return tier[rand.IntN(len(tier))].id
	}
	return routeForTicket(tier, total.draw())
}

func routeForTicket(tier []channelRoute, ticket routeWeight) int {
	i := sort.Search(len(tier), func(i int) bool { return ticket.less(tier[i].weight) })
	return tier[i].id
}
