//go:build settlement_worker_fence_source_qa

// This test-only package compares synthetic observations. It cannot obtain a
// PostgreSQL identity, acquire a transaction lock, produce trusted receipts,
// or authorize a production worker, claim, financial operation or cutover.
package isolatedsettlementworkerfence

import (
	"errors"
	"math"
	"regexp"
)

const (
	syntheticRecoveryPurpose = "settlement_recovery"
	syntheticWalletSource    = "wallet"
	syntheticObservedReview  = "settlement_review_v2"
	syntheticMaxClaimSeconds = 10
)

var (
	syntheticIdentifier = regexp.MustCompile(`^synthetic-[a-z0-9][a-z0-9-]{0,47}$`)
	errMalformed        = errors.New("malformed synthetic recovery evidence")
	errMismatch         = errors.New("synthetic recovery evidence does not match")
	errExpired          = errors.New("synthetic recovery claim expired; new observed claim required")
)

// syntheticGate's principal is intended to model the authenticated original
// session_user OID, not current_user, a string from the client, or a shared
// role selected by SET ROLE. This matcher does not authenticate it.
type syntheticGate struct {
	purpose   string
	epoch     int64
	principal uint32
}

func (g syntheticGate) valid() bool {
	return g.purpose == syntheticRecoveryPurpose && g.epoch > 0 && g.principal != 0
}

type syntheticHandoff struct {
	id            string
	before, after syntheticGate
}

func (h syntheticHandoff) valid() bool {
	return syntheticIdentifier.MatchString(h.id) && h.before.valid() && h.after.valid() &&
		h.before.epoch < math.MaxInt64 && h.after.epoch == h.before.epoch+1 && h.before.principal != h.after.principal
}

// checkSyntheticHandoffReadback checks declarations for the SAME handoff and
// the current gate, rather than any receipt with a greater epoch. Real reads
// must resolve the committed receipt and gate together under the authorized
// database identity. A nil error is not a transaction or handoff certificate.
func checkSyntheticHandoffReadback(expected, readReceipt syntheticHandoff, readCurrent syntheticGate) error {
	if !expected.valid() || !readReceipt.valid() || !readCurrent.valid() {
		return errMalformed
	}
	if expected != readReceipt || readCurrent != readReceipt.after {
		return errMismatch
	}
	return nil
}

// syntheticIntent mirrors only the necessary ORIGINAL measured owner fields.
// Ledger, held allocation, quote, and provider evidence semantics are not
// reimplemented here. PolicyDigest is synthetic and neither a live identifier
// nor proof that the underlying policy was validated.
type syntheticIntent struct {
	requestID     string
	user          uint64
	key           uint64
	keyDigest     [32]byte
	source, state string
	version       uint8
	held, actual  int64
	policyDigest  [32]byte
}

func (i syntheticIntent) valid() bool {
	return syntheticIdentifier.MatchString(i.requestID) && i.user > 0 &&
		(i.key == 0) == (i.keyDigest == [32]byte{}) &&
		i.source == syntheticWalletSource && i.state == syntheticObservedReview && i.version == 1 &&
		i.held >= 0 && i.held <= math.MaxInt32 && i.actual >= 0 && i.actual <= math.MaxInt32 &&
		i.policyDigest != [32]byte{}
}

type syntheticClaim struct {
	owner      syntheticIntent
	custody    syntheticGate
	generation int64
	issuedAt   int64
	leaseUntil int64
}

func (c syntheticClaim) valid() bool {
	return c.owner.valid() && c.custody.valid() && c.generation > 0 &&
		c.issuedAt > 0 && c.leaseUntil > c.issuedAt && c.leaseUntil-c.issuedAt <= syntheticMaxClaimSeconds
}

// checkSyntheticClaimReadback makes no mutation. A real completion must re-lock
// the gate and claim on its own transaction before inspecting or mutating the
// original owner. A worker using a prior generation is not given a new permit
// just because a lease expired or a replacement claim has the same owner.
func checkSyntheticClaimReadback(expected, readClaim syntheticClaim, readOwner syntheticIntent, readGate syntheticGate, databaseNow int64) error {
	if !expected.valid() || !readClaim.valid() || !readOwner.valid() || !readGate.valid() || databaseNow <= 0 {
		return errMalformed
	}
	if expected != readClaim || readOwner != readClaim.owner || readGate != readClaim.custody || databaseNow < readClaim.issuedAt {
		return errMismatch
	}
	if databaseNow >= readClaim.leaseUntil {
		return errExpired
	}
	return nil
}
