// Package moneyidentity contains a source-only V2 association contract. It
// validates structure, not provenance or commit. It has no I/O, persistence,
// runtime callsites, money amounts, or authority to allocate, settle or refund.
package moneyidentity

import (
	"crypto/sha256"
	"errors"
)

var ErrUnattributable = errors.New("missing or incompatible money operation identity")

type UserID int64
type RequestID string
type BusinessEventID string
type GrantID string
type FundingTransferID string
type LedgerOperationID int64
type KeyMovementID int64

// KeyBinding is opaque and copied by value. A zero binding is neither a known
// Key nor permission to substitute another. The digest is from the original
// stored Key identity, never the Key or a digest supplied by the client. Keep
// binding and scope values out of logs and public payloads.
type KeyBinding struct {
	user        UserID
	id          int64
	revision    int64
	fingerprint [sha256.Size]byte
}

func BindOriginalKey(user UserID, id, revision int64, fingerprint [sha256.Size]byte) (KeyBinding, error) {
	k := KeyBinding{user: user, id: id, revision: revision, fingerprint: fingerprint}
	if !k.validFor(user) {
		return KeyBinding{}, ErrUnattributable
	}
	return k, nil
}

func (k KeyBinding) validFor(user UserID) bool {
	return user > 0 && k.user == user && k.id > 0 && k.revision > 0 && k.fingerprint != [sha256.Size]byte{}
}

type RequestSource uint8

const (
	WalletSource RequestSource = iota + 1
	SubscriptionSource
)

type RequestPhase uint8

const (
	Reserve RequestPhase = iota + 1
	ReserveIncrease
	Settle
	Refund
)

// Request identifies the ORIGINAL immutable request and canonical step, not a
// retry count, task presentation ID or a later repricing. NoKey is an explicit
// stored disposition; an omitted Key is not evidence of NoKey. Subscription
// scope requires an immutable subscription and period, and can only associate
// a finite Key movement here (subscription accounting has its own ledger).
type Request struct {
	User                           UserID
	ID                             RequestID
	Source                         RequestSource
	Phase                          RequestPhase
	Step                           uint32
	Key                            KeyBinding
	NoKey                          bool
	SubscriptionID, OriginalPeriod int64
}

type BusinessSource uint8

const (
	PaymentRecharge BusinessSource = iota + 1
	ChainRecharge
	PromotionCredit
	ReferralOrAgentOperation
	CheckInCredit
	RedemptionCredit
	BonusExpiryOrRevocation
	SubscriptionPurchase
	InvoiceFee
	InvoiceFeeReversal
	AdministratorWalletAdjustment
	AdministratorKeyAdjustment
)

// Business is rooted in a separately identified business event, not an
// ordinary request or lane. The event ID comes from the matching business
// source of record. Numeric or textual coincidence with a request or grant ID
// neither creates an association nor changes the scope of a recharge.
type Business struct {
	User   UserID
	Source BusinessSource
	Event  BusinessEventID
	// Only AdministratorKeyAdjustment uses this original Key binding.
	Key KeyBinding
}

type LanePurpose uint8

const (
	FundLane LanePurpose = iota + 1
	CloseLane
)

// Lane describes the original paid-only grant, original finite Key and root
// wallet. This source unit has no mixed-fund or Key-replacement operation.
// Fund and Close are distinct identities even for the same grant. A separate
// zero-remainder close receipt would use CloseLane without inventing a debit
// or credit operation; no such receipt is provided by this package.
type Lane struct {
	User                    UserID
	Grant                   GrantID
	Epoch, HolderGeneration int64
	Funding                 FundingTransferID
	Key                     KeyBinding
	Purpose                 LanePurpose
}

type scopeKind uint8

const (
	requestScope scopeKind = iota + 1
	businessScope
	laneScope
)

// Scope takes exactly one constructor-selected shape. Its private fields make
// validated scopes immutable to callers, and equality compares the entire
// scope by value. The zero value means unclassified and is always rejected.
// No encoding or persistent schema is defined here.
type Scope struct {
	kind     scopeKind
	request  Request
	business Business
	lane     Lane
}

func ForRequest(r Request) (Scope, error) {
	if r.User <= 0 || !boundedID(string(r.ID), 64, true) || r.Step == 0 {
		return Scope{}, ErrUnattributable
	}
	switch r.Phase {
	case Reserve, ReserveIncrease, Settle, Refund:
	default:
		return Scope{}, ErrUnattributable
	}
	if r.NoKey && r.Key != (KeyBinding{}) || !r.NoKey && !r.Key.validFor(r.User) {
		return Scope{}, ErrUnattributable
	}
	switch r.Source {
	case WalletSource:
		if r.SubscriptionID != 0 || r.OriginalPeriod != 0 {
			return Scope{}, ErrUnattributable
		}
	case SubscriptionSource:
		if r.SubscriptionID <= 0 || r.OriginalPeriod <= 0 || r.NoKey {
			return Scope{}, ErrUnattributable
		}
	default:
		return Scope{}, ErrUnattributable
	}
	return Scope{kind: requestScope, request: r}, nil
}

func ForBusiness(b Business) (Scope, error) {
	if b.User <= 0 || !boundedID(string(b.Event), 96, true) {
		return Scope{}, ErrUnattributable
	}
	switch b.Source {
	case PaymentRecharge, ChainRecharge, PromotionCredit, ReferralOrAgentOperation, CheckInCredit,
		RedemptionCredit, BonusExpiryOrRevocation, SubscriptionPurchase, InvoiceFee, InvoiceFeeReversal, AdministratorWalletAdjustment:
		if b.Key != (KeyBinding{}) {
			return Scope{}, ErrUnattributable
		}
	case AdministratorKeyAdjustment:
		if !b.Key.validFor(b.User) {
			return Scope{}, ErrUnattributable
		}
	default:
		return Scope{}, ErrUnattributable
	}
	return Scope{kind: businessScope, business: b}, nil
}

func ForPaidLane(l Lane) (Scope, error) {
	if !boundedID(string(l.Grant), 64, false) || !boundedID(string(l.Funding), 64, false) || l.Epoch <= 0 || l.HolderGeneration <= 0 ||
		!l.Key.validFor(l.User) || (l.Purpose != FundLane && l.Purpose != CloseLane) {
		return Scope{}, ErrUnattributable
	}
	return Scope{kind: laneScope, lane: l}, nil
}

// WalletAssociation classifies the operation HEADER even if it has no detail
// rows. A details-only record, old textual label, or absence of a movement
// cannot manufacture an identity. Equality alone does not confirm persistence.
type WalletAssociation struct {
	id    LedgerOperationID
	scope Scope
}

func AssociateWallet(id LedgerOperationID, user UserID, s Scope) (WalletAssociation, error) {
	var matches bool
	switch s.kind {
	case requestScope:
		matches = s.request.User == user && s.request.Source == WalletSource
	case businessScope:
		matches = s.business.User == user && s.business.Source != AdministratorKeyAdjustment
	case laneScope:
		matches = s.lane.User == user
	}
	if id <= 0 || user <= 0 || !matches {
		return WalletAssociation{}, ErrUnattributable
	}
	return WalletAssociation{id: id, scope: s}, nil
}

// KeyAssociation represents an independently named Key movement; it is not a
// wallet operation, never shares its primary-key namespace, and may exist
// without a wallet operation. An identical scope is not a movement count or a
// proof that the wallet/Key transitions were committed atomically.
type KeyAssociation struct {
	id    KeyMovementID
	scope Scope
}

func AssociateKey(id KeyMovementID, original KeyBinding, s Scope) (KeyAssociation, error) {
	if id <= 0 || !original.validFor(original.user) {
		return KeyAssociation{}, ErrUnattributable
	}
	var matches bool
	switch s.kind {
	case requestScope:
		matches = !s.request.NoKey && s.request.Key == original
	case businessScope:
		matches = s.business.Source == AdministratorKeyAdjustment && s.business.Key == original
	case laneScope:
		matches = s.lane.Key == original
	}
	if !matches {
		return KeyAssociation{}, ErrUnattributable
	}
	return KeyAssociation{id: id, scope: s}, nil
}

// Business IDs are not parsed as rollout-era string prefixes. Reject whitespace,
// punctuation outside the fixed alphabet, Unicode lookalikes and overlong IDs.
func boundedID(id string, maxLen int, extended bool) bool {
	if len(id) < 1 || len(id) > maxLen {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			(!extended && (c == '-' || c == '_')) ||
			(extended && i > 0 && (c == '-' || c == '_' || c == '.' || c == ':')) {
			continue
		}
		return false
	}
	return true
}
