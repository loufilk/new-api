package common

import (
	"container/list"
	"sync"
	"time"
)

// Requests in one second expire together. length counts requests, including
// those sharing a bucket. Callers append monotonic, second-aligned timestamps.
type rateLimitBucket struct {
	second int64
	count  int
}

type rateLimitQueue struct {
	buckets []rateLimitBucket
	length  int
}

func (q *rateLimitQueue) append(second int64) {
	q.length++
	last := len(q.buckets) - 1
	if last >= 0 && q.buckets[last].second == second {
		q.buckets[last].count++
		return
	}
	q.buckets = append(q.buckets, rateLimitBucket{second: second, count: 1})
}

func (q *rateLimitQueue) removeExpired(now, duration int64) {
	if len(q.buckets) == 0 || now-q.buckets[0].second < duration {
		return
	}
	if now-q.buckets[len(q.buckets)-1].second >= duration {
		*q = rateLimitQueue{}
		return
	}
	for now-q.buckets[0].second >= duration {
		q.length -= q.buckets[0].count
		q.buckets = q.buckets[1:]
	}
}

// rateLimitEntry is both a rate-limit bucket and a node in the key-level LRU.
type rateLimitEntry struct {
	lastActive time.Time
	element    *list.Element
	requests   rateLimitQueue
	key        string
}

// InMemoryRateLimiter implements a sliding-window limiter with idle-key eviction.
// Reservations are tracked apart from the LRU so an in-flight request survives
// its key being evicted while it is still running.
type InMemoryRateLimiter struct {
	windowOrigin       time.Time
	store              map[string]*rateLimitEntry
	lru                *list.List
	reservations       map[string]int
	mutex              sync.Mutex
	expirationDuration time.Duration
}

// Init initializes the limiter once. Repeated calls leave the first configuration unchanged.
func (l *InMemoryRateLimiter) Init(expirationDuration time.Duration) {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	if l.store != nil {
		return
	}

	// Anchor second boundaries to the wall clock at initialization, then measure
	// elapsed time monotonically so clock adjustments cannot reorder the queue.
	now := time.Now()
	l.windowOrigin = now.Add(-time.Duration(now.Nanosecond()))
	l.store = make(map[string]*rateLimitEntry)
	l.lru = list.New()
	l.reservations = make(map[string]int)
	l.expirationDuration = expirationDuration
	if expirationDuration > 0 {
		go l.clearExpiredItems(time.NewTicker(expirationDuration).C)
	}
}

// clearExpiredItems periodically removes expired entries from the LRU tail.
func (l *InMemoryRateLimiter) clearExpiredItems(ticks <-chan time.Time) {
	for now := range ticks {
		l.deleteExpiredEntries(now)
	}
}

// deleteExpiredEntries walks only the oldest LRU entries and stops at the first active key.
func (l *InMemoryRateLimiter) deleteExpiredEntries(now time.Time) {
	if l.expirationDuration <= 0 {
		return
	}

	l.mutex.Lock()
	defer l.mutex.Unlock()

	for {
		oldest := l.lru.Back()
		if oldest == nil {
			return
		}

		entry := oldest.Value.(*rateLimitEntry)
		if now.Sub(entry.lastActive) < l.expirationDuration {
			return
		}

		delete(l.store, entry.key)
		l.lru.Remove(oldest)
		entry.element = nil
		entry.requests = rateLimitQueue{}
	}
}

// touchEntry returns the key's bucket, creating it on demand, and marks it as
// the most recently active key. The caller must hold the mutex.
func (l *InMemoryRateLimiter) touchEntry(key string, now time.Time) *rateLimitEntry {
	entry, ok := l.store[key]
	if !ok {
		entry = &rateLimitEntry{
			key:        key,
			lastActive: now,
		}
		entry.element = l.lru.PushFront(entry)
		l.store[key] = entry
		return entry
	}
	entry.lastActive = now
	l.lru.MoveToFront(entry.element)
	return entry
}

// Request parameter duration's unit is seconds
func (l *InMemoryRateLimiter) Request(key string, maxRequestNum int, duration int64) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	now := time.Now()
	entry := l.touchEntry(key, now)
	second := int64(now.Sub(l.windowOrigin) / time.Second)
	entry.requests.removeExpired(second, duration)

	allowed := entry.requests.length < maxRequestNum
	if allowed {
		entry.requests.append(second)
	}

	return allowed
}

// RateLimitReservation counts an active request towards admission until its
// outcome is known. Failed requests release the slot without consuming quota.
type RateLimitReservation struct {
	limiter *InMemoryRateLimiter
	key     string
	once    sync.Once
}

// Reserve admits a request when the key's accepted requests plus its in-flight
// reservations stay below maxRequests. It returns nil when the key is saturated.
func (l *InMemoryRateLimiter) Reserve(key string, maxRequests int, duration int64) *RateLimitReservation {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	now := time.Now()
	entry := l.touchEntry(key, now)
	second := int64(now.Sub(l.windowOrigin) / time.Second)
	entry.requests.removeExpired(second, duration)
	if entry.requests.length+l.reservations[key] >= maxRequests {
		return nil
	}
	l.reservations[key]++
	return &RateLimitReservation{limiter: l, key: key}
}

// Complete releases the reservation. A successful outcome records the request
// in the key's sliding window; a failed one only frees the slot.
func (r *RateLimitReservation) Complete(success bool) {
	if r == nil {
		return
	}
	r.once.Do(func() {
		l := r.limiter
		l.mutex.Lock()
		defer l.mutex.Unlock()
		l.reservations[r.key]--
		if l.reservations[r.key] == 0 {
			delete(l.reservations, r.key)
		}
		if success {
			now := time.Now()
			second := int64(now.Sub(l.windowOrigin) / time.Second)
			l.touchEntry(r.key, now).requests.append(second)
		}
	})
}
