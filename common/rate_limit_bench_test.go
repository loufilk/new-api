package common

import "testing"

func BenchmarkRateLimitQueue(b *testing.B) {
	for _, workload := range []struct {
		name              string
		requestsPerSecond int
	}{
		{"burst", 1024},
		{"steady", 16},
		{"sparse", 1},
	} {
		b.Run(workload.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var queue rateLimitQueue
				for i := range 1024 {
					queue.append(int64(i / workload.requestsPerSecond))
				}
				last := int64(1023 / workload.requestsPerSecond)
				queue.removeExpired(last+1, last/2+1)
			}
		})
	}
}
