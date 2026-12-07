//go:build settlement_worker_fence_source_qa

package isolatedsettlementworkerfence

import (
	"errors"
	"math"
	"testing"
)

// All values are typed synthetic observations. Passing these tests would prove
// only the predicate behaviour, never a database role, lock or commit.
func syntheticFixtureGate(epoch int64, principal uint32) syntheticGate {
	return syntheticGate{purpose: syntheticRecoveryPurpose, epoch: epoch, principal: principal}
}

func TestSyntheticRecoveryHandoffExactReadback(t *testing.T) {
	first, next, later := syntheticFixtureGate(8, 11), syntheticFixtureGate(9, 13), syntheticFixtureGate(10, 17)
	handoff := syntheticHandoff{id: "synthetic-cutover-1", before: first, after: next}
	if err := checkSyntheticHandoffReadback(handoff, handoff, next); err != nil {
		t.Fatal("exact synthetic receipt and current gate rejected")
	}
	for _, tc := range []struct {
		name      string
		want, got syntheticHandoff
		readGate  syntheticGate
		kind      error
	}{
		{"missing receipt", handoff, syntheticHandoff{}, next, errMalformed},
		{"old observed gate", handoff, handoff, first, errMismatch},
		{"already advanced again", handoff, handoff, later, errMismatch},
		{"other receipt", handoff, syntheticHandoff{id: "synthetic-cutover-2", before: first, after: next}, next, errMismatch},
		{"same authenticated principal", handoff, syntheticHandoff{id: handoff.id, before: first, after: syntheticFixtureGate(9, 11)}, next, errMalformed},
		{"jump epoch", handoff, syntheticHandoff{id: handoff.id, before: first, after: later}, later, errMalformed},
		{"backwards rollback", handoff, syntheticHandoff{id: handoff.id, before: next, after: first}, first, errMalformed},
		{"overflow", syntheticHandoff{id: handoff.id, before: syntheticFixtureGate(math.MaxInt64, 11), after: next}, handoff, next, errMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkSyntheticHandoffReadback(tc.want, tc.got, tc.readGate); !errors.Is(err, tc.kind) {
				t.Fatal("mismatched or unqualified synthetic handoff did not fail closed")
			}
		})
	}
}

func TestSyntheticSettlementClaimDoesNotTransferOriginalCustody(t *testing.T) {
	gate := syntheticFixtureGate(8, 11)
	owner := syntheticIntent{requestID: "synthetic-owner-1", user: 101, key: 102, keyDigest: [32]byte{1},
		source: syntheticWalletSource, state: syntheticObservedReview, version: 1, held: 120, actual: 140, policyDigest: [32]byte{2}}
	claim := syntheticClaim{owner: owner, custody: gate, generation: 3, issuedAt: 100, leaseUntil: 110}
	if err := checkSyntheticClaimReadback(claim, claim, owner, gate, 109); err != nil {
		t.Fatal("identical living synthetic claim rejected")
	}
	if err := checkSyntheticClaimReadback(claim, claim, owner, gate, 110); !errors.Is(err, errExpired) {
		t.Fatal("expired synthetic lease incorrectly accepted")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*syntheticClaim, *syntheticIntent, *syntheticGate)
		kind   error
	}{
		{"reclaimed in same epoch", func(c *syntheticClaim, _ *syntheticIntent, _ *syntheticGate) { c.generation++ }, errMismatch},
		{"new authenticated worker", func(_ *syntheticClaim, _ *syntheticIntent, g *syntheticGate) { *g = syntheticFixtureGate(9, 13) }, errMismatch},
		{"same epoch different login", func(_ *syntheticClaim, _ *syntheticIntent, g *syntheticGate) { g.principal++ }, errMismatch},
		{"other capability", func(_ *syntheticClaim, _ *syntheticIntent, g *syntheticGate) { g.purpose = "refund" }, errMalformed},
		{"wrong original request", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.requestID = "synthetic-owner-2" }, errMismatch},
		{"wrong wallet owner", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.user++ }, errMismatch},
		{"wrong Key ID", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.key++ }, errMismatch},
		{"wrong Key digest", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.keyDigest[0]++ }, errMismatch},
		{"wrong held", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.held++ }, errMismatch},
		{"wrong actual", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.actual++ }, errMismatch},
		{"changed policy", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.policyDigest[0]++ }, errMismatch},
		{"missing policy", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.policyDigest = [32]byte{} }, errMalformed},
		{"future profile", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.version++ }, errMalformed},
		{"held-only", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.state = "held_v2" }, errMalformed},
		{"unknown usage", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.state = "delivery_unknown_v2" }, errMalformed},
		{"subscription", func(_ *syntheticClaim, o *syntheticIntent, _ *syntheticGate) { o.source = "subscription" }, errMalformed},
		{"lease extension", func(c *syntheticClaim, _ *syntheticIntent, _ *syntheticGate) { c.leaseUntil++ }, errMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			otherClaim, otherOwner, otherGate := claim, owner, gate
			tc.mutate(&otherClaim, &otherOwner, &otherGate)
			if err := checkSyntheticClaimReadback(claim, otherClaim, otherOwner, otherGate, 109); !errors.Is(err, tc.kind) {
				t.Fatal("wrong synthetic claim custody did not fail closed")
			}
		})
	}
}
