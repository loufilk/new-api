package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// A completed owner is not reusable upstream authority, including zero-price
// or already-covered retries. This stays pure: no funding or database access.
func TestBillingReserveRejectsTerminalOwner(t *testing.T) {
	for _, state := range []string{"settled", "refunded", "task_owned"} {
		for _, strict := range []bool{false, true} {
			for _, quota := range []int{0, 1, 200} {
				t.Run(state, func(t *testing.T) {
					s := &BillingSession{preConsumedQuota: 100, trusted: true}
					s.settled = state == "settled"
					s.refunded = state == "refunded"
					s.taskOwned = state == "task_owned"
					if strict {
						require.ErrorIs(t, s.ReserveBeforeSubmit(quota), model.ErrBillingFinalized)
					} else {
						require.ErrorIs(t, s.Reserve(quota), model.ErrBillingFinalized)
					}
					require.Equal(t, 100, s.preConsumedQuota)
				})
			}
		}
	}
}
