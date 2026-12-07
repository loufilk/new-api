package model

import (
	"context"
	"sync"
)

const selectedWalletTransactionLimit = 4

// selectedWalletTransactionGate bounds local contention before a selected
// wallet transaction borrows a database connection. It also covers original
// wallet readback and unused-refund execution after their identity is known.
// PostgreSQL remains the authority for balances, original receipts, account
// limits and writer epochs. Intent persistence, generic measured-settlement
// recovery and upstream dispatch never hold a slot.
type selectedWalletTransactionGate struct {
	mu    sync.Mutex
	users map[int]*selectedWalletTransactionQueue
}

type selectedWalletTransactionQueue struct {
	slots chan struct{}
	refs  int // Both waiting callers and callers holding a slot.
}

var selectedWalletTransactions selectedWalletTransactionGate

// acquire uses the caller's existing context without extending its deadline or
// adding an overload classification. Its private callers already validate
// the context and original user identity. A release is safe to call only once
// semantically, and sync.OnceFunc also makes defensive duplicate calls harmless.
func (g *selectedWalletTransactionGate) acquire(ctx context.Context, userID int) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	if g.users == nil {
		g.users = make(map[int]*selectedWalletTransactionQueue)
	}
	queue := g.users[userID]
	if queue == nil {
		queue = &selectedWalletTransactionQueue{slots: make(chan struct{}, selectedWalletTransactionLimit)}
		g.users[userID] = queue
	}
	queue.refs++
	g.mu.Unlock()

	select {
	case queue.slots <- struct{}{}:
		// A slot and cancellation can become ready together. Do not enter a
		// financial transaction with an already canceled context in that race.
		if err := ctx.Err(); err != nil {
			<-queue.slots
			g.releaseReference(userID, queue)
			return nil, err
		}
		return sync.OnceFunc(func() {
			// Never hold the map mutex across a channel operation. Other users
			// and cancellation cleanup must remain independent of this queue.
			<-queue.slots
			g.releaseReference(userID, queue)
		}), nil
	case <-ctx.Done():
		g.releaseReference(userID, queue)
		return nil, ctx.Err()
	}
}

func (g *selectedWalletTransactionGate) releaseReference(userID int, queue *selectedWalletTransactionQueue) {
	g.mu.Lock()
	defer g.mu.Unlock()
	queue.refs--
	if queue.refs == 0 {
		delete(g.users, userID)
	}
}
