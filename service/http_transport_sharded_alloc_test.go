package service

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShardedRoundTripperCachedOriginDoesNotAllocate(t *testing.T) {
	s := &shardedRoundTripper{n: 4}
	const origin = "https://upstream.example:443"
	s.pickShard(origin)
	allocations := testing.AllocsPerRun(1000, func() {
		s.pickShard(origin)
	})
	assert.Zero(t, allocations, "a cached origin must reuse its counter rather than allocate a discarded one per request")
}

func TestShardedRoundTripperConcurrentFirstUseSharesCounter(t *testing.T) {
	s := &shardedRoundTripper{n: 4}
	const workers, requests = 32, 128
	var counts [4]atomic.Uint32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			<-start
			for range requests {
				counts[s.pickShard("https://new-upstream.example:443")].Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	for shard := range counts {
		assert.Equal(t, uint32(workers*requests/len(counts)), counts[shard].Load(), "shard %d", shard)
	}
}

// Keep the origin parameter and function-call boundary of the previous method.
// Inlining a constant origin directly into LoadOrStore would hide its boxing
// allocation and understate the old request-path allocation count.
func benchmarkLegacyShardPick(s *shardedRoundTripper, origin string) uint32 {
	if s.n <= 1 {
		return 0
	}
	counter, _ := s.counters.LoadOrStore(origin, &atomic.Uint32{})
	return (counter.(*atomic.Uint32).Add(1) - 1) % s.n
}

func BenchmarkShardedRoundTripperCachedOrigin(b *testing.B) {
	const origin = "https://upstream.example:443"
	for _, variant := range []string{"Current", "BaselineLoadOrStore"} {
		b.Run(variant, func(b *testing.B) {
			s := &shardedRoundTripper{n: 4}
			s.pickShard(origin)
			b.ReportAllocs()
			if variant == "BaselineLoadOrStore" {
				for b.Loop() {
					benchmarkLegacyShardPick(s, origin)
				}
				return
			}
			for b.Loop() {
				s.pickShard(origin)
			}
		})
	}
}
