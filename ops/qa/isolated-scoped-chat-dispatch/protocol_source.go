//go:build scoped_chat_dispatch_claim_source_qa

// Synthetic shape conformance only. Nothing in this test-only package obtains
// live row locks, authenticates inputs, writes money, or returns send authority.
package isolatedscopedchatdispatch

import (
	"math"
	"regexp"
)

const (
	syntheticHeld    = "held_v2"
	syntheticUnknown = "delivery_unknown_v2"
	syntheticMark    = "scoped_dispatch_claimed"
	syntheticProfile = "synthetic-isolated-native-chat-tls-short-v1"
)

var syntheticLabel = regexp.MustCompile(`^synthetic-[a-z0-9][a-z0-9-]{0,47}$`)

type fixtureDigest [32]byte
type fixtureNonce [16]byte

type fixtureOwner struct {
	requestID                   string
	userID, keyID               int64
	fingerprint                 fixtureDigest
	source                      string
	held, sourceHeld, tokenHeld int64
	paid, bonus, reward         int64
}

type fixtureHoldStatus uint8

const (
	fixtureHoldUnknown fixtureHoldStatus = iota
	fixtureHoldFreshACK
	fixtureHoldExistingReplay
	fixtureHoldReadback
)

// A declarative, synthetic description of who observed the original hold
// commit. Neither the nonce nor this struct witnesses a real transaction.
type fixtureHoldProvenance struct {
	status     fixtureHoldStatus
	invocation fixtureNonce
}

type fixtureOwnerState struct {
	original          fixtureOwner
	state, diagnostic string
	prehold           fixtureHoldProvenance // Historical, not a persisted owner field.
}

type fixtureLockedKey struct {
	userID, keyID, revision            int64
	fingerprint                        fixtureDigest
	enabled, finite, current, retained bool
}

type fixtureClaim struct {
	original              fixtureOwner
	keyRevision           int64
	claim, invocation     fixtureNonce
	ordinal               int
	channelID             int64
	egressEpoch           uint64
	profile, model, group string
	ingress, wire, tariff fixtureDigest
	cap                   uint64
	stream                bool
}

func validFixtureOwner(r fixtureOwner) bool {
	return syntheticLabel.MatchString(r.requestID) && r.userID > 0 && r.keyID > 0 &&
		r.fingerprint != (fixtureDigest{}) && r.source == "wallet" && r.held > 0 &&
		r.held <= math.MaxInt32 && r.sourceHeld == r.held && r.tokenHeld == r.held &&
		r.paid >= 0 && r.paid <= r.held && r.bonus >= 0 && r.bonus <= r.held-r.paid &&
		r.reward == r.held-r.paid-r.bonus
}

func validFixtureClaim(candidate fixtureClaim, held fixtureOwnerState, key fixtureLockedKey) bool {
	return validFixtureOwner(held.original) && held.state == syntheticHeld && held.diagnostic == "" && held.original == candidate.original &&
		key.userID == held.original.userID && key.keyID == held.original.keyID &&
		key.fingerprint == held.original.fingerprint && key.enabled && key.finite && key.current && key.retained &&
		key.revision > 0 && key.revision == candidate.keyRevision &&
		candidate.claim != (fixtureNonce{}) && candidate.invocation != (fixtureNonce{}) && candidate.ordinal == 1 && candidate.channelID > 0 && candidate.egressEpoch > 0 &&
		candidate.profile == syntheticProfile && syntheticLabel.MatchString(candidate.model) && syntheticLabel.MatchString(candidate.group) &&
		candidate.ingress != (fixtureDigest{}) && candidate.wire != (fixtureDigest{}) && candidate.tariff != (fixtureDigest{}) &&
		candidate.cap > 0 && candidate.cap <= math.MaxInt32/2 && !candidate.stream
}

func fixtureFreshOriginalHold(candidate fixtureClaim, before fixtureOwnerState) bool {
	return before.prehold.status == fixtureHoldFreshACK &&
		before.prehold.invocation != (fixtureNonce{}) && before.prehold.invocation == candidate.invocation
}

type fixtureCommitStatus uint8

const (
	fixtureCommitUncertain fixtureCommitStatus = iota
	fixtureCommitFreshACK
	fixtureCommitExisting
	fixtureCommitKnownRollback
)

type fixtureClaimObservation struct {
	status     fixtureCommitStatus
	after      fixtureOwnerState
	persisted  *fixtureClaim
	priorClaim *fixtureClaim
}

// These are descriptions of synthetic receipt sets, not booleans or opaque
// values an application can consume as a permit.
type fixtureDisposition uint8

const (
	fixtureReject fixtureDisposition = iota
	fixtureReviewNoReissue
	fixtureFreshMarkedShapeOnly
	fixtureExistingNoReissue
	fixtureRollbackNoReissue
)

func inspectFixtureClaim(proposed fixtureClaim, before fixtureOwnerState, key fixtureLockedKey, obs fixtureClaimObservation) fixtureDisposition {
	if !validFixtureClaim(proposed, before, key) {
		return fixtureReject
	}
	if obs.status == fixtureCommitUncertain {
		// Exact later readback never elevates unknown ACK into fresh admission.
		return fixtureReviewNoReissue
	}
	if obs.status == fixtureCommitKnownRollback {
		if obs.priorClaim == nil && obs.persisted == nil && obs.after == before {
			return fixtureRollbackNoReissue
		}
		return fixtureReject
	}
	if obs.after.original != before.original || obs.after.state != syntheticUnknown ||
		obs.after.diagnostic != syntheticMark || obs.persisted == nil {
		return fixtureReject
	}
	switch obs.status {
	case fixtureCommitFreshACK:
		if fixtureFreshOriginalHold(proposed, before) && obs.priorClaim == nil && *obs.persisted == proposed {
			return fixtureFreshMarkedShapeOnly
		}
	case fixtureCommitExisting:
		// A matching original owner and wire with another nonce is still the
		// already persisted claim, not permission to replace or reissue it.
		persisted := *obs.persisted
		compare := proposed
		compare.claim, compare.invocation = persisted.claim, persisted.invocation
		if obs.priorClaim != nil && *obs.priorClaim == persisted && persisted.claim != (fixtureNonce{}) && persisted.invocation != (fixtureNonce{}) && persisted == compare {
			return fixtureExistingNoReissue
		}
	}
	return fixtureReject
}

type fixtureTerminalKind uint8

const (
	fixtureGenericRefund fixtureTerminalKind = iota
	fixtureGenericSettle
	fixtureScopedMeasured
	fixtureScopedUnsent
)

// The model sketches only shape prerequisites for the later measured intent
// port. It never grants settlement or refunds; the unsent path stays HOLD.
type fixtureTerminalObservation struct {
	kind        fixtureTerminalKind
	owner       fixtureOwnerState
	storedClaim *fixtureClaim
	fromResult  fixtureClaim
	usageDigest fixtureDigest
	actual      int64
}

func fixtureMeasuredPrerequisitesOnly(observed fixtureTerminalObservation, original fixtureClaim, prior fixtureOwnerState, key fixtureLockedKey) bool {
	return validFixtureClaim(original, prior, key) && fixtureFreshOriginalHold(original, prior) && observed.kind == fixtureScopedMeasured &&
		observed.owner.original == original.original && observed.owner.state == syntheticUnknown &&
		observed.owner.diagnostic == syntheticMark && observed.storedClaim != nil &&
		*observed.storedClaim == original && observed.fromResult == original &&
		observed.usageDigest != (fixtureDigest{}) && observed.actual >= 0 &&
		observed.actual <= original.original.held
}
