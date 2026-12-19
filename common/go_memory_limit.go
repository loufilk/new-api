package common

import (
	"math"
	"runtime/debug"
)

// goMemoryLimit returns GOMEMLIMIT in bytes, or zero when it is not set.
func goMemoryLimit() uint64 {
	limit := debug.SetMemoryLimit(-1)
	if limit <= 0 || limit >= math.MaxInt64 {
		return 0
	}
	return uint64(limit)
}
