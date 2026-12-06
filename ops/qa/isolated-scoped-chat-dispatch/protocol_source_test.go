//go:build scoped_chat_dispatch_claim_source_qa

package isolatedscopedchatdispatch

import (
	"math"
	"testing"
)

func fixtureDispatch() (fixtureClaim, fixtureOwnerState, fixtureLockedKey, fixtureOwnerState) {
	owner := fixtureOwner{
		requestID: "synthetic-request", userID: 11, keyID: 17, fingerprint: fixtureDigest{1}, source: "wallet",
		held: 100, sourceHeld: 100, tokenHeld: 100, paid: 72, bonus: 20, reward: 8,
	}
	before := fixtureOwnerState{
		original: owner, state: syntheticHeld,
		prehold: fixtureHoldProvenance{fixtureHoldFreshACK, fixtureNonce{7}},
	}
	after := fixtureOwnerState{original: owner, state: syntheticUnknown, diagnostic: syntheticMark}
	key := fixtureLockedKey{
		userID: 11, keyID: 17, revision: 4, fingerprint: fixtureDigest{1},
		enabled: true, finite: true, current: true, retained: true,
	}
	proposed := fixtureClaim{
		original: owner, keyRevision: 4, claim: fixtureNonce{1}, invocation: fixtureNonce{7}, ordinal: 1, channelID: 2, egressEpoch: 3,
		profile: syntheticProfile, model: "synthetic-model", group: "synthetic-group",
		ingress: fixtureDigest{2}, wire: fixtureDigest{3}, tariff: fixtureDigest{4}, cap: 32,
	}
	return proposed, before, key, after
}

func TestFixtureDispatchFreshMarkIsNotHeldOrReissue(t *testing.T) {
	proposed, before, key, after := fixtureDispatch()
	assert := func(label string, observation fixtureClaimObservation, want fixtureDisposition) {
		t.Helper()
		if got := inspectFixtureClaim(proposed, before, key, observation); got != want {
			t.Fatalf("%s: observed class %d; want %d", label, got, want)
		}
	}
	winner := proposed
	winner.claim = fixtureNonce{9}
	oldUnknown := after
	oldUnknown.diagnostic = "upstream_delivery_unknown"
	changedAmounts := after
	changedAmounts.original.tokenHeld--
	wrongDigest := proposed
	wrongDigest.wire[0]++
	assert("fresh post-COMMIT shape", fixtureClaimObservation{fixtureCommitFreshACK, after, &proposed, nil}, fixtureFreshMarkedShapeOnly)
	assert("fresh ACK claimed over an existing row", fixtureClaimObservation{fixtureCommitFreshACK, after, &proposed, &proposed}, fixtureReject)
	assert("existing marker without corresponding prior claim observation", fixtureClaimObservation{fixtureCommitExisting, after, &proposed, nil}, fixtureReject)
	assert("no owner transition", fixtureClaimObservation{fixtureCommitFreshACK, before, &proposed, nil}, fixtureReject)
	assert("old unknown transition", fixtureClaimObservation{fixtureCommitFreshACK, oldUnknown, &proposed, nil}, fixtureReject)
	assert("no claim row", fixtureClaimObservation{fixtureCommitFreshACK, after, nil, nil}, fixtureReject)
	assert("changed hold", fixtureClaimObservation{fixtureCommitFreshACK, changedAmounts, &proposed, nil}, fixtureReject)
	assert("changed wire", fixtureClaimObservation{fixtureCommitFreshACK, after, &wrongDigest, nil}, fixtureReject)
	assert("claim minted by other invocation", fixtureClaimObservation{fixtureCommitFreshACK, after, &winner, nil}, fixtureReject)
	assert("existing same claim", fixtureClaimObservation{fixtureCommitExisting, after, &proposed, &proposed}, fixtureExistingNoReissue)
	assert("existing other request attempt nonce", fixtureClaimObservation{fixtureCommitExisting, after, &winner, &winner}, fixtureExistingNoReissue)
	assert("existing without mark", fixtureClaimObservation{fixtureCommitExisting, before, &proposed, nil}, fixtureReject)
	assert("unknown with matching proof readback", fixtureClaimObservation{fixtureCommitUncertain, after, &proposed, nil}, fixtureReviewNoReissue)
	assert("unknown before Do or missing proof readback", fixtureClaimObservation{fixtureCommitUncertain, before, nil, nil}, fixtureReviewNoReissue)
	assert("known rollback", fixtureClaimObservation{fixtureCommitKnownRollback, before, nil, nil}, fixtureRollbackNoReissue)
	assert("mislabeled rollback", fixtureClaimObservation{fixtureCommitKnownRollback, after, &proposed, nil}, fixtureReject)
}

func TestFixtureFreshClaimRequiresFreshOriginalHeldProvenanceInSameInvocation(t *testing.T) {
	proposed, before, key, after := fixtureDispatch()
	// Keep owner, claimed bytes, Key, state change, and alleged claim ACK
	// identical. Only the prior hold provenance varies.
	obs := fixtureClaimObservation{fixtureCommitFreshACK, after, &proposed, nil}
	if got := inspectFixtureClaim(proposed, before, key, obs); got != fixtureFreshMarkedShapeOnly {
		t.Fatalf("positive fixture class %d", got)
	}
	for _, prior := range []fixtureHoldProvenance{
		{fixtureHoldUnknown, before.prehold.invocation},
		{fixtureHoldExistingReplay, before.prehold.invocation},
		{fixtureHoldReadback, before.prehold.invocation},
		{fixtureHoldFreshACK, fixtureNonce{9}},
		{fixtureHoldFreshACK, fixtureNonce{}},
		{},
	} {
		modified := before
		modified.prehold = prior
		if got := inspectFixtureClaim(proposed, modified, key, obs); got != fixtureReject {
			t.Fatalf("historical/unowned held observation accepted as fresh: %d", got)
		}
	}
	for _, mark := range []string{syntheticMark, "upstream_delivery_unknown", "other-prior-mark"} {
		modified := before
		modified.diagnostic = mark
		if got := inspectFixtureClaim(proposed, modified, key, obs); got != fixtureReject {
			t.Fatalf("already marked held observation accepted as fresh: %d", got)
		}
	}
}

func TestFixtureDispatchRejectsBadAmountsWithCoherentEvidence(t *testing.T) {
	for _, tc := range []struct {
		label  string
		mutate func(*fixtureOwner)
	}{
		{"zero but matching held and splits", func(r *fixtureOwner) {
			r.held, r.sourceHeld, r.tokenHeld = 0, 0, 0
			r.paid, r.bonus, r.reward = 0, 0, 0
		}},
		{"abnormally high but matching amounts", func(r *fixtureOwner) {
			r.held, r.sourceHeld, r.tokenHeld = math.MaxInt64, math.MaxInt64, math.MaxInt64
			r.paid, r.bonus, r.reward = math.MaxInt64, 0, 0
		}},
		{"nonconserving split", func(r *fixtureOwner) { r.paid++ }},
		{"overflowing split", func(r *fixtureOwner) { r.paid = math.MaxInt64 }},
		{"negative share", func(r *fixtureOwner) { r.paid, r.bonus = -1, 93 }},
		{"wallet total mismatch", func(r *fixtureOwner) { r.sourceHeld-- }},
		{"Key total mismatch", func(r *fixtureOwner) { r.tokenHeld-- }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			proposed, before, key, after := fixtureDispatch()
			tc.mutate(&before.original)
			proposed.original, after.original = before.original, before.original
			if got := inspectFixtureClaim(proposed, before, key, fixtureClaimObservation{fixtureCommitFreshACK, after, &proposed, nil}); got != fixtureReject {
				t.Fatalf("coherent invalid amount passed: %d", got)
			}
		})
	}
}

func TestFixtureDispatchMatchesOriginalHeldOwnerAndLockedKey(t *testing.T) {
	for _, tc := range []struct {
		label  string
		mutate func(*fixtureClaim, *fixtureOwnerState, *fixtureLockedKey)
	}{
		{"not-synthetic", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) {
			b.original.requestID = "production-request"
			p.original.requestID = b.original.requestID
		}},
		{"unexpected source", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) {
			p.original.source, b.original.source = "subscription", "subscription"
		}},
		{"wrong held state", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { b.state = syntheticUnknown }},
		{"different original owner", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.original.userID++ }},
		{"new Key", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.keyID++ }},
		{"changed Key permissions", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.revision++ }},
		{"replacement Key credential", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.fingerprint[0]++ }},
		{"disabled Key", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.enabled = false }},
		{"expired Key", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.current = false }},
		{"deleted Key", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.retained = false }},
		{"unlimited Key", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { k.finite = false }},
		{"second attempt", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.ordinal++ }},
		{"unstamped channel", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.egressEpoch = 0 }},
		{"not short fixture profile", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.profile = "public" }},
		{"empty tariff or body evidence", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.tariff = fixtureDigest{} }},
		{"missing output cap", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.cap = 0 }},
		{"stream not yet qualified", func(p *fixtureClaim, b *fixtureOwnerState, k *fixtureLockedKey) { p.stream = true }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			proposed, before, key, after := fixtureDispatch()
			tc.mutate(&proposed, &before, &key)
			after.original = before.original
			if got := inspectFixtureClaim(proposed, before, key, fixtureClaimObservation{fixtureCommitFreshACK, after, &proposed, nil}); got != fixtureReject {
				t.Fatalf("invalid original claim saw disposition %d", got)
			}
		})
	}
}

func TestFixtureMarkedUnknownNeverConfersGenericTerminalAuthority(t *testing.T) {
	proposed, before, key, after := fixtureDispatch()
	original := fixtureTerminalObservation{
		kind: fixtureScopedMeasured, owner: after, storedClaim: &proposed,
		fromResult: proposed, usageDigest: fixtureDigest{6}, actual: 48,
	}
	if !fixtureMeasuredPrerequisitesOnly(original, proposed, before, key) {
		t.Fatal("matching scoped measured evidence needs to meet shape only")
	}
	for _, mutate := range []func(*fixtureTerminalObservation){
		func(o *fixtureTerminalObservation) { o.kind = fixtureGenericRefund },
		func(o *fixtureTerminalObservation) { o.kind = fixtureGenericSettle },
		func(o *fixtureTerminalObservation) { o.kind = fixtureScopedUnsent },
		func(o *fixtureTerminalObservation) { o.owner.state = syntheticHeld },
		func(o *fixtureTerminalObservation) { o.owner.diagnostic = "upstream_delivery_unknown" },
		func(o *fixtureTerminalObservation) { o.storedClaim = nil },
		func(o *fixtureTerminalObservation) { o.fromResult.claim[0]++ },
		func(o *fixtureTerminalObservation) { o.fromResult.keyRevision++ },
		func(o *fixtureTerminalObservation) { o.fromResult.egressEpoch++ },
		func(o *fixtureTerminalObservation) { o.fromResult.ingress[0]++ },
		func(o *fixtureTerminalObservation) { o.fromResult.wire[0]++ },
		func(o *fixtureTerminalObservation) { o.fromResult.tariff[0]++ },
		func(o *fixtureTerminalObservation) { o.fromResult.cap++ },
		func(o *fixtureTerminalObservation) { o.usageDigest = fixtureDigest{} },
		func(o *fixtureTerminalObservation) { o.actual = -1 },
		func(o *fixtureTerminalObservation) { o.actual = proposed.original.held + 1 },
	} {
		modified := original
		mutate(&modified)
		if fixtureMeasuredPrerequisitesOnly(modified, proposed, before, key) {
			t.Fatal("non-exact or generic terminal shape passed")
		}
	}
}
