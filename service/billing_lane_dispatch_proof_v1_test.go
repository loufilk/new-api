package service

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Stubbed receipt assertions only; no claim of real dispatch or PG evidence.
func paidLaneDispatchProofFixture(t *testing.T) (paidLaneOwnerRef, paidLaneTextQuote, model.PaidLaneV1Receipt) {
	t.Helper()
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	quote, _, err := paidlanequote.Canonical(paidlanequote.Quote(s.quote))
	require.NoError(t, err)
	return s.owner, s.quote, model.PaidLaneV1Receipt{
		Owner: paidLaneModelOwnerRef(s.owner), Quote: quote, State: "lane_dispatched_v1", Committed: true,
	}
}

func TestSealedDispatchProofIsOneShotAndOwnsExactBody(t *testing.T) {
	owner, quote, receipt := paidLaneDispatchProofFixture(t)
	body := []byte(paidLaneTestBody)
	var markCalls atomic.Int32
	gate, err := newPaidLaneDispatchGate(func(_ context.Context, got model.PaidLaneV1OwnerRef, outbound [sha256.Size]byte, ip string) (model.PaidLaneV1Receipt, bool, error) {
		markCalls.Add(1)
		if got != receipt.Owner || outbound != quote.OutboundDigest || ip != "192.0.2.1" {
			t.Error("the mark call did not carry the original owner, hash, and admission input")
			return model.PaidLaneV1Receipt{}, false, errPaidLaneAdapter
		}
		return receipt, true, nil
	}, owner, quote, body, "192.0.2.1")
	require.NoError(t, err)
	body[0] ^= 1 // mutating caller memory cannot alter the committed bytes
	gateCopy := *gate
	out := make(chan *paidLaneDispatchTicket, 16)
	var group sync.WaitGroup
	for i := range 16 {
		attempt := gate
		if i%2 == 0 {
			attempt = &gateCopy
		}
		group.Go(func() {
			pass, err := attempt.authorize(t.Context())
			if err == nil {
				out <- pass
			}
		})
	}
	group.Wait()
	close(out)
	require.Len(t, out, 1)
	require.EqualValues(t, 1, markCalls.Load())
	ticket := <-out
	ticketCopy := *ticket
	inputs := make(chan paidLaneDispatchInput, 16)
	for i := range 16 {
		attempt := ticket
		if i%2 == 0 {
			attempt = &ticketCopy
		}
		group.Go(func() {
			input, err := attempt.take(t.Context())
			if err == nil {
				inputs <- input
			}
		})
	}
	group.Wait()
	close(inputs)
	require.Len(t, inputs, 1)
	input := <-inputs
	require.Equal(t, owner, input.Owner)
	require.Equal(t, []byte(paidLaneTestBody), input.Body)
	require.Equal(t, quote.OutboundDigest, sha256.Sum256(input.Body))
	require.Equal(t, quote.OutboundDigest, input.OutboundDigest)
}

func TestSealedDispatchProofRejectsNonFreshOrAmbiguousReceipts(t *testing.T) {
	for _, kind := range []string{"no_ack", "lookup", "held_reserve", "unknown", "repeated", "wrong_owner", "wrong_cap", "wrong_quote", "unproven_actual", "counter_event", "commit_ambiguity", "canceled_after_commit"} {
		t.Run(kind, func(t *testing.T) {
			owner, quote, receipt := paidLaneDispatchProofFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			gate, err := newPaidLaneDispatchGate(func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error) {
				calls++
				switch kind {
				case "no_ack":
					receipt.Committed = false
				case "lookup":
					return receipt, false, nil
				case "held_reserve":
					receipt.State = "lane_held_v1"
				case "unknown":
					receipt.State = "lane_unknown_v1"
				case "repeated":
					receipt.Replayed = true
				case "wrong_owner":
					receipt.Owner.Generation++
				case "wrong_cap":
					receipt.Owner.Reserved++
				case "wrong_quote":
					quote.OutputLimit++
					receipt.Quote, _, _ = paidlanequote.Canonical(paidlanequote.Quote(quote))
				case "unproven_actual":
					receipt.Actual = 22
				case "counter_event":
					receipt.AccountingEventID = owner.RequestID
				case "commit_ambiguity":
					return receipt, true, context.DeadlineExceeded
				case "canceled_after_commit":
					cancel()
				}
				return receipt, true, nil
			}, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
			require.NoError(t, err)
			ticket, err := gate.authorize(ctx)
			require.Nil(t, ticket)
			require.Error(t, err)
			ticket, err = gate.authorize(t.Context())
			require.Nil(t, ticket)
			require.Error(t, err)
			require.Equal(t, 1, calls, "never retry the mark or switch ownership")
		})
	}
}

func TestSealedDispatchProofCanceledTakeCannotBeRevived(t *testing.T) {
	owner, quote, receipt := paidLaneDispatchProofFixture(t)
	calls := 0
	mark := func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error) {
		calls++
		return receipt, calls == 1, nil // only the first durable transition is fresh
	}
	_, err := newPaidLaneDispatchGate(mark, owner, quote, []byte(paidLaneTestBody+" "), "192.0.2.1")
	require.Error(t, err)
	gate, err := newPaidLaneDispatchGate(mark, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
	require.NoError(t, err)
	ticket, err := gate.authorize(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	input, err := ticket.take(ctx)
	require.Empty(t, input.Body)
	require.Error(t, err)
	input, err = ticket.take(t.Context())
	require.Empty(t, input.Body)
	require.Error(t, err)
	reopened, err := newPaidLaneDispatchGate(mark, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
	require.NoError(t, err)
	second, err := reopened.authorize(t.Context())
	require.Nil(t, second)
	require.Error(t, err)
	require.Equal(t, 2, calls, "a new gate can inspect but cannot get another fresh transition")
	canceledGate, err := newPaidLaneDispatchGate(mark, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
	require.NoError(t, err)
	_, err = canceledGate.authorize(ctx)
	require.Error(t, err)
	_, err = canceledGate.authorize(t.Context())
	require.Error(t, err)
	require.Equal(t, 2, calls, "an already canceled context cannot contact the marker")
}

func TestSealedDispatchProofRetainsOriginalLifecycle(t *testing.T) {
	for _, stage := range []string{"authorize_before_take", "authorize_before_enqueue", "take_before_enqueue", "changed_final_bytes", "only_one_enqueue_claim"} {
		t.Run(stage, func(t *testing.T) {
			owner, quote, receipt := paidLaneDispatchProofFixture(t)
			gate, err := newPaidLaneDispatchGate(func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error) {
				return receipt, true, nil
			}, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
			require.NoError(t, err)
			authCtx, cancelAuth := context.WithCancel(t.Context())
			defer cancelAuth()
			ticket, err := gate.authorize(authCtx)
			require.NoError(t, err)
			if stage == "authorize_before_take" {
				cancelAuth()
				input, err := ticket.take(context.Background())
				require.Error(t, err)
				require.Empty(t, input.Body)
				return
			}
			takeCtx, cancelTake := context.WithCancel(t.Context())
			defer cancelTake()
			input, err := ticket.take(takeCtx)
			require.NoError(t, err)
			switch stage {
			case "authorize_before_enqueue":
				cancelAuth()
			case "take_before_enqueue":
				cancelTake()
			case "changed_final_bytes":
				input.Body = append(input.Body, ' ')
			case "only_one_enqueue_claim":
				require.NoError(t, input.claimEnqueue(t.Context()))
			}
			copy := input
			require.Error(t, copy.claimEnqueue(context.Background()))
		})
	}
}
