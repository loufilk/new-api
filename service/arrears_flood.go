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
// can refuse a flood of them before it reads their bodies.

const (
	arrearsFloodWindow   = 10 * time.Second
	arrearsFloodMaxUsers = 10000
)

type arrearsFlood struct {
	windowStart time.Time
	refusals    int
	// carried is what a window took over from the one before it: the
	// threshold while a flood runs on, zero otherwise.
	carried int
	// announced is set once the window's first early refusal was reported.
	announced bool
}

var arrearsFloods = struct {
	sync.Mutex
	users map[int]*arrearsFlood
	// tracked mirrors len(users) so the request path of every other user
	// costs one atomic load.
	tracked atomic.Int32
}{users: make(map[int]*arrearsFlood)}

// NoteArrearsRefusal counts one request refused because the user's account is
// exhausted. A window that ended is replaced by a new one.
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
	flood.refusals++
}

// ArrearsFloodActive reports whether the user has had threshold refusals in
// the running window. A window that ends with threshold refusals of its own
// hands the flood over to the next one, so requests keep being refused early
// for as long as they keep coming at that rate, and are let through again in
// the window after they slow down. started is true for the first request
// refused early in a window.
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
		if age >= 2*arrearsFloodWindow || flood.refusals-flood.carried < threshold {
			delete(arrearsFloods.users, userID)
			arrearsFloods.tracked.Store(int32(len(arrearsFloods.users)))
			return false, false
		}
		*flood = arrearsFlood{windowStart: now, refusals: threshold, carried: threshold}
	}
	if flood.refusals < threshold {
		return false, false
	}
	started = !flood.announced
	flood.announced = true
	return true, started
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
