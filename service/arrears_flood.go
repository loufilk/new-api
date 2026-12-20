package service

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// A user whose account has nothing left to pay with may keep sending
// requests. Each one is refused at billing, after its whole body has been
// uploaded and parsed. Refusals are counted per user here so that the relay
// can refuse a flood of them before it reads their bodies. Once an account
// lookup confirms exhaustion during a flood, the refusal decision is cached
// per user with exponential backoff (1s, 2s, 4s, capped at 5s) so sustained
// floods do not turn into database query pressure; lookup errors after a
// confirmed exhaustion keep refusing and back off on the same schedule, while
// lookup errors before any confirmation let the request through.

const (
	arrearsFloodWindow        = 10 * time.Second
	arrearsFloodMaxUsers      = 10000
	arrearsDecisionInitialTTL = time.Second
	arrearsDecisionMaxTTL     = 5 * time.Second
)

type arrearsFlood struct {
	windowStart     time.Time
	billingRefusals int
	probeAvailable  bool
	// announced is set once the window's first early refusal was reported.
	announced bool
	// confirmedExhausted caches a confirmed exhausted-account decision for
	// this flood until nextCheckAt; consecutive exhausted or failed checks
	// double checkInterval from arrearsDecisionInitialTTL up to
	// arrearsDecisionMaxTTL.
	confirmedExhausted bool
	nextCheckAt        time.Time
	checkInterval      time.Duration
}

var arrearsFloods = struct {
	sync.Mutex
	users map[int]*arrearsFlood
	// tracked mirrors len(users) so the request path of every other user
	// costs one atomic load.
	tracked atomic.Int32
}{users: make(map[int]*arrearsFlood)}

// NoteArrearsRefusal counts one request refused by billing because the user's
// account is exhausted. A window that ended is replaced by a new one.
func NoteArrearsRefusal(userID int, now time.Time) {
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood == nil {
		if len(arrearsFloods.users) >= arrearsFloodMaxUsers {
			for id, entry := range arrearsFloods.users {
				if now.Sub(entry.windowStart) >= arrearsFloodWindow {
					delete(arrearsFloods.users, id)
				}
			}
			if len(arrearsFloods.users) >= arrearsFloodMaxUsers {
				arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
				return
			}
		}
		flood = &arrearsFlood{windowStart: now}
		arrearsFloods.users[userID] = flood
		arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
	}
	if now.Sub(flood.windowStart) >= arrearsFloodWindow {
		*flood = arrearsFlood{windowStart: now}
	}
	flood.billingRefusals++
}

// ArrearsFloodActive reports whether billing has refused the threshold number
// of requests in the running window. A carried flood lets one request probe
// billing in each new window before refusing the rest.
func ArrearsFloodActive(userID int, threshold int, now time.Time) (active bool, started bool) {
	if threshold <= 0 || arrearsFloods.tracked.Load() == 0 {
		return false, false
	}
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood == nil {
		return false, false
	}
	if age := now.Sub(flood.windowStart); age >= arrearsFloodWindow {
		if age >= 2*arrearsFloodWindow || flood.billingRefusals < threshold {
			delete(arrearsFloods.users, userID)
			arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
			return false, false
		}
		*flood = arrearsFlood{
			windowStart:        now,
			billingRefusals:    threshold,
			probeAvailable:     true,
			confirmedExhausted: flood.confirmedExhausted,
			nextCheckAt:        flood.nextCheckAt,
			checkInterval:      flood.checkInterval,
		}
	}
	if flood.billingRefusals < threshold {
		return false, false
	}
	started = !flood.announced
	flood.announced = true
	return true, started
}

// ClaimArrearsFloodCheck reports whether this request should query the user's
// speed-billing account at now. Before exhaustion is confirmed in a flood, no
// decision is cached yet so every request looks up. Once exhaustion is
// confirmed, it returns false until nextCheckAt, and when due it advances
// nextCheckAt provisionally by the current interval so concurrent requests
// keep using the cached decision while the single claimant runs the lookup.
func ClaimArrearsFloodCheck(userID int, now time.Time) bool {
	if arrearsFloods.tracked.Load() == 0 {
		return true
	}
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood == nil || !flood.confirmedExhausted {
		return true
	}
	if now.Before(flood.nextCheckAt) {
		return false
	}
	flood.nextCheckAt = now.Add(flood.checkInterval)
	return true
}

// RecordArrearsFloodCheck records the outcome of an account lookup during an
// active flood and reports whether the request should be refused. A funded
// account clears the flood and lets the request through. A confirmed exhausted
// account caches the refusal with doubling backoff (1s -> 2s -> 4s -> 5s). A
// failed lookup keeps refusing and backs off if exhaustion was already
// confirmed in this flood, and otherwise lets the request through.
func RecordArrearsFloodCheck(userID int, exhausted bool, lookupFailed bool, now time.Time) bool {
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	if !lookupFailed && !exhausted {
		delete(arrearsFloods.users, userID)
		arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
		return false
	}
	flood := arrearsFloods.users[userID]
	if lookupFailed {
		if flood == nil || !flood.confirmedExhausted {
			return false
		}
		flood.checkInterval = min(flood.checkInterval*2, arrearsDecisionMaxTTL)
		flood.nextCheckAt = now.Add(flood.checkInterval)
		return true
	}
	if flood != nil {
		if !flood.confirmedExhausted || flood.checkInterval <= 0 {
			flood.confirmedExhausted = true
			flood.checkInterval = arrearsDecisionInitialTTL
		} else {
			flood.checkInterval = min(flood.checkInterval*2, arrearsDecisionMaxTTL)
		}
		flood.nextCheckAt = now.Add(flood.checkInterval)
	}
	return true
}

// ArrearsFloodProbe lets one request per carried window reach billing. The
// caller must complete it so a request accepted by billing can clear the flood.
func ArrearsFloodProbe(userID int, threshold int, now time.Time) (baseline int, ok bool) {
	if threshold <= 0 || arrearsFloods.tracked.Load() == 0 {
		return 0, false
	}
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood == nil || now.Sub(flood.windowStart) >= arrearsFloodWindow ||
		flood.billingRefusals < threshold || !flood.probeAvailable {
		return 0, false
	}
	flood.probeAvailable = false
	return flood.billingRefusals, true
}

// CompleteArrearsFloodProbe clears a flood when billing accepted its probe.
func CompleteArrearsFloodProbe(userID, baseline int) {
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood != nil && flood.billingRefusals == baseline {
		delete(arrearsFloods.users, userID)
		arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
	}
}

// ClearArrearsFlood forgets the user's refusals, once the account has funds
// again.
func ClearArrearsFlood(userID int) {
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	delete(arrearsFloods.users, userID)
	arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
}

// ArrearsRefusalError is the error billing returns for an exhausted account,
// for a request refused before billing is reached.
func ArrearsRefusalError() *types.NewAPIError {
	return speedBillingClientError(model.ErrSpeedBillingInsufficientBalance)
}
