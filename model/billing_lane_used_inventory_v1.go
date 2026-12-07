package model

import (
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
)

// This is a consistency assessment, not a return/close transition. Its result
// does not authorize persistence or establish where the input came from.
// Input inventory is only CLAIMED exhaustive. An internally consistent omitted
// cancellation can be omitted from both inventory and evidence without changing
// any spent counter. No digest, count or successful result here proves absence.
//
// A producer must read the stopped grant, immutable funding, ALL same-
// epoch owners, usage, terminal events and related root-ledger entries from one
// fenced snapshot. New reservations and old writers must be excluded. Committed
// provenance must be established separately; hashes alone do not establish it.
// Existing 06-sealed-unused-return.sql stays unchanged. The separately sealed
// used-return adapter must acquire its own locks and reload its own inventory;
// this offline assessment cannot authorize that write.
type billingLaneV1UsedPaidInventory struct {
	Grant             billingLaneV1Grant
	Control           billingLaneV1Control
	LinkedFundingID   string
	Funding           billingLaneV1Transfer
	FundingOperation  BalanceLedgerOperation
	FundingRows       []BalanceLedger
	ClaimedRequestIDs []string // exact, sorted, unique; not an authenticated inventory
	Owners            []billingLaneV1Owner
	Usage             []billingLaneV1UsageEvidence
	Settlements       []billingLaneV1SettlementEvent
	Cancellations     []billingLaneV1CancellationEvent
	RelatedRootRows   []BalanceLedger // any post-funding debit/refund is unsupported
}

// Deliberately no Grant, writable plan, Committed, ReadyToClose or permission
// field. These quantities are observations of the supplied offline evidence.
type billingLaneV1UsedPaidAssessment struct {
	ObservedSpent, ObservedPaidRemainder, ObservedKeyRemainder int
	SettledRequests, NeverDispatchedCancellations              int
}

var errBillingLaneV1UsedInventory = errors.New("inconsistent or unsupported offline used-lane inventory")

// Limit for one exhaustively reconciled grant, not a retention policy.
// Oversized input is refused, never silently shortened or reported complete.
const billingLaneV1UsedInventoryMax = billingLaneV1OwnerCapacity

func assessOfflineBillingLaneV1UsedPaidInventory(s billingLaneV1UsedPaidInventory) (billingLaneV1UsedPaidAssessment, error) {
	g, b := s.Grant, s.Grant.Binding
	if !g.valid() || g.Phase != "stopped" || g.Held != 0 || g.OpenRequests != 0 ||
		g.PaidReturned != 0 || g.KeyReturned != 0 ||
		s.Control.LastEpoch != b.Epoch || s.Control.LastGeneration != b.Generation {
		return billingLaneV1UsedPaidAssessment{}, errBillingLaneV1UsedInventory
	}
	return assessBillingLaneV1TerminalInventory(s, g.PaidAvailable, g.KeyAvailable)
}

// The financial boundary is either the currently stopped remainder or the
// immutable amount already returned by a drained grant. Both require all
// original terminal evidence. This helper does not rewrite a grant or control
// snapshot to make a historical replay look like a new close authorization.
func assessBillingLaneV1TerminalInventory(s billingLaneV1UsedPaidInventory, paidRemainder, keyRemainder int) (billingLaneV1UsedPaidAssessment, error) {
	bad := func() (billingLaneV1UsedPaidAssessment, error) {
		return billingLaneV1UsedPaidAssessment{}, errBillingLaneV1UsedInventory
	}
	g, f, b := s.Grant, s.Funding, s.Grant.Binding
	if !g.valid() || g.Held != 0 || g.OpenRequests != 0 || len(s.RelatedRootRows) != 0 ||
		paidRemainder < 0 || keyRemainder < 0 ||
		int64(paidRemainder)+int64(g.Spent) != int64(g.PaidBudget) ||
		int64(keyRemainder)+int64(g.Spent) != int64(g.KeyBudget) ||
		!f.Binding.same(b) || f.TransferID != s.LinkedFundingID || f.Amount != g.PaidBudget || f.Amount != g.KeyBudget ||
		s.Control.LaneID != b.LaneID || s.Control.UserID != b.UserID || s.Control.TokenID != b.TokenID ||
		s.Control.TokenFingerprint != b.TokenFingerprint || s.Control.LastEpoch < b.Epoch || s.Control.LastGeneration < b.Generation ||
		s.Control.LastEpoch-b.Epoch != s.Control.LastGeneration-b.Generation {
		return bad()
	}
	signature, err := billingLaneV1FundingSignature(b, f.TransferID, f.Amount, f.InitialLeaseExpiresAt)
	if err != nil || signature != f.Signature || len(s.FundingRows) != 1 || f.LedgerOperationID <= 0 ||
		f.InitialLeaseExpiresAt > g.LeaseExpiresAt {
		return bad()
	}
	for _, value := range []int{f.PaidBefore, f.PaidAfter, f.KeyRemainingBefore, f.KeyRemainingAfter, f.KeyUsed} {
		if value < 0 || value > common.MaxWalletQuota {
			return bad()
		}
	}
	if int64(f.PaidBefore)-int64(f.PaidAfter) != int64(f.Amount) || int64(f.KeyRemainingBefore)-int64(f.KeyRemainingAfter) != int64(f.Amount) {
		return bad()
	}
	entry := billingLaneV1FundingEntry(b, f.TransferID, f.Amount)
	op, row := s.FundingOperation, s.FundingRows[0]
	if op.Id != f.LedgerOperationID || op.IdempotencyKey != entry.IdempotencyKey || !verifyReplay(&op, entry, ledgerOpDebit) ||
		op.TotalBefore != f.PaidBefore || op.TotalAfter != f.PaidAfter || row.Id <= 0 || row.OperationId != op.Id ||
		row.IdempotencyKey != entry.IdempotencyKey || row.UserId != b.UserID || row.Account != string(AccountPaid) ||
		row.Delta != -f.Amount || row.BalanceBefore != f.PaidBefore || row.BalanceAfter != f.PaidAfter ||
		row.TotalBefore != op.TotalBefore || row.TotalAfter != op.TotalAfter || row.Reason != entry.Reason ||
		row.ReferenceType != entry.ReferenceType || row.ReferenceId != entry.ReferenceId || row.RequestId != "" || row.OperatorId != 0 {
		return bad()
	}
	n := len(s.ClaimedRequestIDs)
	if n == 0 || n > billingLaneV1UsedInventoryMax || len(s.Owners) != n || len(s.Usage) > n || len(s.Settlements) > n || len(s.Cancellations) > n ||
		len(s.Settlements)+len(s.Cancellations) != n || len(s.Usage) != len(s.Settlements) {
		return bad()
	}
	// Historical use is owner existence, not positive spend. A stopped
	// generation with only never-dispatched cancellations is not unused;
	// every retained owner still needs its exact zero-cost terminal proof.
	if g.Spent == 0 && len(s.Cancellations) != n {
		return bad()
	}
	ids := make(map[string]bool, n)
	for i, id := range s.ClaimedRequestIDs {
		if !billingLaneV1ID.MatchString(id) || (i > 0 && id <= s.ClaimedRequestIDs[i-1]) {
			return bad()
		}
		ids[id] = false
	}
	usage := make(map[string]billingLaneV1UsageEvidence, len(s.Usage))
	for _, u := range s.Usage {
		if _, ok := ids[u.RequestID]; !ok {
			return bad()
		}
		if _, duplicate := usage[u.RequestID]; duplicate {
			return bad()
		}
		usage[u.RequestID] = u
	}
	settled := make(map[string]billingLaneV1SettlementEvent, len(s.Settlements))
	for _, e := range s.Settlements {
		if _, ok := ids[e.RequestID]; !ok {
			return bad()
		}
		if _, duplicate := settled[e.RequestID]; duplicate {
			return bad()
		}
		settled[e.RequestID] = e
	}
	cancelled := make(map[string]billingLaneV1CancellationEvent, len(s.Cancellations))
	for _, e := range s.Cancellations {
		if _, ok := ids[e.RequestID]; !ok {
			return bad()
		}
		if _, duplicate := cancelled[e.RequestID]; duplicate {
			return bad()
		}
		cancelled[e.RequestID] = e
	}
	var total int64
	finalSnapshotSeen := false
	for _, owner := range s.Owners {
		seen, exists := ids[owner.RequestID]
		if !exists || seen || !owner.matches(b) {
			return bad()
		}
		ids[owner.RequestID] = true
		// PostgreSQL JSONB may reorder keys and alter whitespace. The strict
		// typed codec rejects malformed supplied records and hashes canonical
		// semantics, not physical JSON bytes. Any duplicates dropped by JSONB
		// before readback remain subject to original-write provenance.
		q, err := paidlanequote.Decode(owner.Quote)
		if err != nil {
			return bad()
		}
		_, digest, err := paidlanequote.Canonical(q)
		if err != nil {
			return bad()
		}
		ref := PaidLaneV1OwnerRef{RequestID: owner.RequestID, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation,
			UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision,
			UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, QuoteDigest: digest, Reserved: owner.SourceHeld}
		u, hasUsage := usage[ref.RequestID]
		e, hasSettlement := settled[ref.RequestID]
		c, hasCancellation := cancelled[ref.RequestID]
		switch owner.State {
		case "lane_settled_v1":
			if !hasUsage || !hasSettlement || hasCancellation {
				return bad()
			}
			actual, err := settleBillingLaneV1Evidence(ref, q, u)
			if err != nil || actual != owner.ActualQuota || !e.matches(ref, q, u, actual) ||
				!usedInventoryCounters(g.PaidBudget, e.PaidAvailableBefore, e.KeyAvailableBefore, e.HeldBefore, e.SpentBefore, e.OpenBefore) ||
				!usedInventoryCounters(g.PaidBudget, e.PaidAvailableAfter, e.KeyAvailableAfter, e.HeldAfter, e.SpentAfter, e.OpenAfter) {
				return bad()
			}
			finalSnapshotSeen = finalSnapshotSeen || (e.PaidAvailableAfter == paidRemainder && e.KeyAvailableAfter == keyRemainder && e.HeldAfter == 0 && e.OpenAfter == 0 && e.SpentAfter == g.Spent)
			total += int64(actual) // at most 4096 * MaxQuota; fits int64
		case "lane_refunded_v1":
			if hasUsage || hasSettlement || !hasCancellation || !c.matches(ref) ||
				!usedInventoryCounters(g.PaidBudget, c.PaidAvailableBefore, c.KeyAvailableBefore, c.HeldBefore, c.SpentBefore, c.OpenBefore) ||
				!usedInventoryCounters(g.PaidBudget, c.PaidAvailableAfter, c.KeyAvailableAfter, c.HeldAfter, c.SpentAfter, c.OpenAfter) {
				return bad()
			}
			finalSnapshotSeen = finalSnapshotSeen || (c.PaidAvailableAfter == paidRemainder && c.KeyAvailableAfter == keyRemainder && c.HeldAfter == 0 && c.OpenAfter == 0 && c.SpentAfter == g.Spent)
		default: // held, dispatched, unknown, review and ordinary refunds are not terminal proof
			return bad()
		}
	}
	if total != int64(g.Spent) || !finalSnapshotSeen {
		return bad()
	}
	// Positive settlements serialize on one grant and monotonically increment
	// spent. Their intervals must tile [0, spent], catching gaps/overlap even
	// where total(actual) happens to agree. This is NOT a full event sequence:
	// cancellations/reservations do not advance spent and have no sequence ID.
	chain := slices.Clone(s.Settlements)
	slices.SortFunc(chain, func(a, b billingLaneV1SettlementEvent) int {
		if a.SpentBefore < b.SpentBefore {
			return -1
		}
		if a.SpentBefore > b.SpentBefore {
			return 1
		}
		return 0
	})
	cursor := 0
	boundaries := map[int]bool{0: true}
	for _, e := range chain {
		if e.SpentBefore != cursor {
			return bad()
		}
		cursor = e.SpentAfter
		boundaries[cursor] = true
	}
	if cursor != g.Spent {
		return bad()
	}
	for _, c := range s.Cancellations {
		if !boundaries[c.SpentBefore] {
			return bad()
		}
	}
	return billingLaneV1UsedPaidAssessment{ObservedSpent: g.Spent, ObservedPaidRemainder: paidRemainder,
		ObservedKeyRemainder: keyRemainder, SettledRequests: len(settled), NeverDispatchedCancellations: len(cancelled)}, nil
}

func usedInventoryCounters(budget, paid, key, held, spent, open int) bool {
	for _, value := range []int{paid, key, held, spent, open} {
		if value < 0 || value > budget {
			return false
		}
	}
	return paid == key && int64(paid)+int64(held)+int64(spent) == int64(budget) && open <= held && (open == 0) == (held == 0)
}
