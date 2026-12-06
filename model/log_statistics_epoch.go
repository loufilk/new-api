package model

import "sync/atomic"

// Fixed stripes bound memory independently of the number of users. Collisions
// only expire another user's display snapshot; they cannot share query data.
var logStatisticsEpochs [256]atomic.Uint64
var allLogStatisticsEpoch atomic.Uint64

// LogStatisticsEpoch identifies local log mutations. Other instances expire via
// the bounded display TTL; this is never an account balance or permission cache.
func LogStatisticsEpoch(userID int) [2]uint64 {
	return [2]uint64{allLogStatisticsEpoch.Load(), logStatisticsEpochs[uint(userID)%256].Load()}
}

// InvalidateLogStatistics is called only after a committed log write. A zero
// user ID invalidates all display statistics, as needed after retention deletes.
func InvalidateLogStatistics(userID int) {
	if userID <= 0 {
		allLogStatisticsEpoch.Add(1)
		return
	}
	logStatisticsEpochs[uint(userID)%256].Add(1)
}
