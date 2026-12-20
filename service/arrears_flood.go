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
// can refuse a flood of them before it reads their bodies. Every account
// lookup during an active flood is claimed so at most one request per user
// queries the account per interval (1s, 2s, 4s, capped at 5s). Once a lookup
// confirms exhaustion, other requests are refused from the cached decision for
// up to arrearsDecisionMaxAge (15s) after the last confirmation. If lookups
// fail, the confirmation is not renewed: one failed check at the 5s cadence
// does not open the gate while the next lookup runs, whereas two consecutive
// failed checks do; a user who topped up is refused for at most 15s while
// lookups fail, and for at most 5s when lookups work.

const (
	arrearsFloodWindow        = 10 * time.Second
	arrearsFloodMaxUsers      = 10000
	arrearsDecisionInitialTTL = time.Second
	arrearsDecisionMaxTTL     = 5 * time.Second
	// arrearsDecisionMaxAge bounds how long a confirmed exhaustion may keep
	// refusing requests when subsequent account lookups fail: three max
	// intervals (15s) survive one failed check at the 5s cadence with room for
	// the following lookup to finish, while two consecutive failed checks open
	// the gate so a user who topped up is refused for at most 15s.
	arrearsDecisionMaxAge = 3 * arrearsDecisionMaxTTL
)

type arrearsFlood struct {
	windowStart     time.Time
	billingRefusals int
	probeAvailable  bool
	// announced is set once the window's first early refusal was reported.
	announced bool
	// confirmedAt is the time of the last lookup that confirmed the account
	// was exhausted in this flood. Requests that do not claim a lookup are
	// refused only while now.Sub(confirmedAt) < arrearsDecisionMaxAge.
	// nextCheckAt and checkInterval pace claimed lookups from
	// arrearsDecisionInitialTTL up to arrearsDecisionMaxTTL.
	confirmedAt   time.Time
	nextCheckAt   time.Time
	checkInterval time.Duration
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
			windowStart:     now,
			billingRefusals: threshold,
			probeAvailable:  true,
			confirmedAt:     flood.confirmedAt,
			nextCheckAt:     flood.nextCheckAt,
			checkInterval:   flood.checkInterval,
		}
	}
	if flood.billingRefusals < threshold {
		return false, false
	}
	started = !flood.announced
	flood.announced = true
	return true, started
}

// ClaimArrearsFloodCheck decides whether this request should claim the next
// account lookup at now, and if not, whether it should be refused on the
// cached decision. Every lookup during a flood (including before the first
// confirmation) is claimed by advancing nextCheckAt provisionally, so at most
// one request queries the account per interval. At the very start of a flood,
// requests that arrive during the first lookup are let through because there is
// no decision yet. Non-claimants are refused only if exhaustion was confirmed
// less than arrearsDecisionMaxAge (15s) ago; otherwise they are let through
// without a lookup.
func ClaimArrearsFloodCheck(userID int, now time.Time) (claim bool, refuse bool) {
	if arrearsFloods.tracked.Load() == 0 {
		return false, false
	}
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	flood := arrearsFloods.users[userID]
	if flood == nil {
		return false, false
	}
	if flood.nextCheckAt.IsZero() || !now.Before(flood.nextCheckAt) {
		provisional := flood.checkInterval
		if provisional <= 0 {
			provisional = arrearsDecisionInitialTTL
		}
		flood.nextCheckAt = now.Add(provisional)
		return true, false
	}
	refuse = !flood.confirmedAt.IsZero() && now.Sub(flood.confirmedAt) < arrearsDecisionMaxAge
	return false, refuse
}

// RecordArrearsFloodCheck records a claimant's account lookup outcome and
// reports whether the request should be refused. A funded account clears the
// flood and lets the request through. Exhausted or failed lookups advance
// checkInterval (1s -> 2s -> 4s -> 5s) and schedule nextCheckAt from now.
// Exhaustion renews confirmedAt and refuses; a failed lookup does not renew
// confirmedAt and refuses only while the last confirmation is younger than
// arrearsDecisionMaxAge (15s).
func RecordArrearsFloodCheck(userID int, exhausted bool, lookupFailed bool, now time.Time) bool {
	arrearsFloods.Lock()
	defer arrearsFloods.Unlock()
	if !lookupFailed && !exhausted {
		delete(arrearsFloods.users, userID)
		arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
		return false
	}
	flood := arrearsFloods.users[userID]
	if flood == nil {
		return !lookupFailed
	}
	if flood.checkInterval <= 0 {
		flood.checkInterval = arrearsDecisionInitialTTL
	} else {
		flood.checkInterval = min(flood.checkInterval*2, arrearsDecisionMaxTTL)
	}
	flood.nextCheckAt = now.Add(flood.checkInterval)
	if lookupFailed {
		return !flood.confirmedAt.IsZero() && now.Sub(flood.confirmedAt) < arrearsDecisionMaxAge
	}
	flood.confirmedAt = now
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
