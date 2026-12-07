package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// FundedLaneRuntimeConfig is an operator manifest. The independently installed
// writer epoch and lane control owner must attest the same database, restricted
// login, executable and retired writer roster. A flag or a caller DB alone does
// not confer authority. The sealed lane-v1 fixture is a separate installation.
type FundedLaneRuntimeConfig struct {
	Version          string  `json:"version"`
	SystemIdentifier string  `json:"system_identifier"`
	DatabaseOID      int64   `json:"database_oid"`
	LoginOID         int64   `json:"login_oid"`
	OwnerOID         int64   `json:"owner_oid"`
	Generation       int64   `json:"generation"`
	CandidateSHA256  string  `json:"candidate_sha256"`
	RetiredLoginOIDs []int64 `json:"retired_login_oids"`
}

// Account limits are allocated to grants at funding, never aggregated on an
// individual request. Their sum over all undrained grants cannot exceed the
// independently enrolled account policy. Quota is also bounded by paid+Key
// escrow; pending is a separate simultaneous-owner limit.
type FundedLaneV1GrantLimits struct {
	MaxPending       int
	MaxReservedQuota int
}

type FundedLaneV1GrantSnapshot struct {
	Grant             PaidLaneV1GrantRef
	FundingTransferID string
	PaidBudget        int
	KeyBudget         int
	PaidAvailable     int
	KeyAvailable      int
	Held              int
	Spent             int
	PaidReturned      int
	KeyReturned       int
	OpenRequests      int
	Phase             string
	LeaseExpiresAt    int64
	Limits            FundedLaneV1GrantLimits
	Committed         bool
	Replayed          bool
}

type FundedLaneV1CloseReceipt struct {
	Grant             PaidLaneV1GrantRef
	ReturnID          string
	FundingTransferID string
	ReturnedQuota     int
	SpentQuota        int
	SettledRequests   int
	CancelledRequests int
	InventoryDigest   string
	Committed         bool
	Replayed          bool
}

var ErrFundedLaneV1Unavailable = errors.New("funded lane runtime authorization unavailable")
var ErrFundedLaneV1Capacity = errors.New("funded lane grant capacity unavailable")

// The private store retains original-owner transactional primitives. Runtime
// construction requires the independent production authorization below; the
// legacy isolated-fixture capability and source seals remain unchanged.
type FundedLaneRuntimeV1 struct {
	store         *PaidLaneV1Store
	main          *gorm.DB
	pool          *sql.DB
	epoch         billingAdmissionWriterEpochExpectation
	anchor        *gorm.DB
	maintenance   *FundedLaneRuntimeV1
	isMaintenance bool
}

func NewFundedLaneRuntimeV1(ctx context.Context, db *gorm.DB, cfg FundedLaneRuntimeConfig) (*FundedLaneRuntimeV1, error) {
	if ctx == nil || ctx.Err() != nil || cfg.Version != "funded-lane-v1" || db == nil || DB == nil ||
		len(cfg.CandidateSHA256) != sha256.Size*2 || strings.ToLower(cfg.CandidateSHA256) != cfg.CandidateSHA256 {
		return nil, ErrFundedLaneV1Unavailable
	}
	digest, err := hex.DecodeString(cfg.CandidateSHA256)
	if err != nil {
		return nil, ErrFundedLaneV1Unavailable
	}
	epoch := billingAdmissionWriterEpochExpectation{systemID: cfg.SystemIdentifier, databaseOID: cfg.DatabaseOID,
		loginOID: cfg.LoginOID, ownerOID: cfg.OwnerOID, generation: cfg.Generation, retiredOID: append([]int64(nil), cfg.RetiredLoginOIDs...)}
	copy(epoch.candidate[:], digest)
	if _, valid := epoch.canonicalRoster(); !valid {
		return nil, ErrFundedLaneV1Unavailable
	}
	actual, err := billingAdmissionRunningExecutableDigest()
	if err != nil || actual != epoch.candidate {
		return nil, ErrFundedLaneV1Unavailable
	}
	pool := ordinaryBillingAdmissionMainPool(db)
	if pool == nil || pool == ordinaryBillingAdmissionMainPool(DB) {
		return nil, ErrFundedLaneV1Unavailable
	}
	if err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return lockBillingAdmissionWriterEpochTx(tx, DB, ordinaryBillingAdmissionMainPool(DB), epoch)
	}); err != nil {
		return nil, ErrFundedLaneV1Unavailable
	}
	r := &FundedLaneRuntimeV1{main: db, pool: pool, epoch: epoch, anchor: DB}
	r.store = &PaidLaneV1Store{db: db, cap: billingLaneV1LabCapability{runtime: r}}
	if err = r.transaction(ctx, func(tx *gorm.DB) error { return verifyFundedLaneV1InstallationTx(tx, r) }); err != nil {
		return nil, err
	}
	if err := checkBillingProjectionReady(ctx, db, false); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *FundedLaneRuntimeV1) valid() bool {
	return r != nil && r.store != nil && r.main != nil && r.anchor != nil && r.anchor == DB && r.pool != nil &&
		r.store.db == r.main && r.store.cap.runtime == r && ordinaryBillingAdmissionMainPool(r.main) == r.pool
}

func (r *FundedLaneRuntimeV1) transaction(ctx context.Context, apply func(*gorm.DB) error) error {
	if !r.valid() || ctx == nil || ctx.Err() != nil || apply == nil {
		return ErrFundedLaneV1Unavailable
	}
	if err := r.store.validateDatabase(ctx); err != nil {
		return err
	}
	err := r.main.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1AuthorityTx(tx, r.store.cap); err != nil {
			return err
		}
		return apply(tx)
	})
	if err != nil {
		return err
	}
	return ctx.Err()
}

func (r *FundedLaneRuntimeV1) Reserve(ctx context.Context, ref PaidLaneV1OwnerRef, quote []byte, clientIP string) (PaidLaneV1Receipt, error) {
	if !r.valid() {
		return PaidLaneV1Receipt{}, ErrFundedLaneV1Unavailable
	}
	q, err := paidlanequote.Decode(quote)
	if err != nil || q.Version != 2 {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	minimum, err := common.QuotaFromDecimalStrict(decimal.NewFromInt(int64(q.InputLimit)).Add(decimal.NewFromInt(int64(q.OutputLimit)).Mul(decimal.NewFromFloat(q.CompletionRatio))).Mul(decimal.NewFromFloat(q.ModelRatio)).Mul(decimal.NewFromFloat(q.GroupRatio)).Ceil())
	if err != nil || minimum < 1 || ref.Reserved < minimum {
		return PaidLaneV1Receipt{}, ErrFundedLaneV1Capacity
	}
	return r.store.Reserve(ctx, ref, quote, clientIP)
}

func (r *FundedLaneRuntimeV1) Lookup(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	if !r.valid() {
		return PaidLaneV1Receipt{}, ErrFundedLaneV1Unavailable
	}
	return r.store.Lookup(ctx, ref)
}

func (r *FundedLaneRuntimeV1) Observe(ctx context.Context, ref PaidLaneV1OwnerRef, proof PaidLaneV1TerminalUsageProof) (PaidLaneV1Receipt, PaidLaneV1TerminalUsageProof, error) {
	if !r.valid() {
		return PaidLaneV1Receipt{}, PaidLaneV1TerminalUsageProof{}, ErrFundedLaneV1Unavailable
	}
	return r.store.Observe(ctx, ref, proof)
}

func (r *FundedLaneRuntimeV1) Settle(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	if !r.valid() {
		return PaidLaneV1Receipt{}, ErrFundedLaneV1Unavailable
	}
	return r.store.Settle(ctx, ref)
}

func (r *FundedLaneRuntimeV1) CancelBeforeDispatch(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1CancellationReceipt, error) {
	if !r.valid() {
		return PaidLaneV1CancellationReceipt{}, ErrFundedLaneV1Unavailable
	}
	return r.store.CancelBeforeDispatch(ctx, ref)
}

// Allocation and return are the only runtime operations that acquire the root
// wallet/Key financial row locks. IDs and the complete original binding must be
// retained across any error, including a lost COMMIT response.
func (r *FundedLaneRuntimeV1) FundGrant(ctx context.Context, ref PaidLaneV1GrantRef, transferID string, quota int, leaseExpiresAt int64, limits FundedLaneV1GrantLimits) (FundedLaneV1GrantSnapshot, error) {
	r = r.maintenanceRuntime()
	if !ref.binding().valid() || limits.MaxPending < 1 || limits.MaxPending > 4096 ||
		limits.MaxReservedQuota < 1 || limits.MaxReservedQuota > quota || quota > common.MaxQuota {
		return FundedLaneV1GrantSnapshot{}, ErrFundedLaneV1Capacity
	}
	var snapshot FundedLaneV1GrantSnapshot
	var publication fundedLaneV1CounterPublication
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		// The authorization trigger consumes this transaction-local intent only
		// under the independently qualified runtime login and account policy.
		if err := tx.Exec("SELECT newapi_funded_lane_control_v1.prepare_transfer(?,?,?,?,?,?,?)", "allocation", ref.UserID, ref.LaneID, ref.Epoch, transferID, limits.MaxPending, limits.MaxReservedQuota).Error; err != nil {
			return err
		}
		_, replayed, err := fundPaidLaneGrantV1Tx(tx, r.store.cap, ref.binding(), transferID, quota, leaseExpiresAt)
		if err != nil {
			return err
		}
		snapshot, err = readFundedLaneV1GrantTx(tx, ref)
		if err != nil {
			return err
		}
		if snapshot.Limits != limits {
			return errBillingLaneV1Owner
		}
		snapshot.Replayed = replayed
		publication, err = fundedLaneV1TransferPublicationTx(tx, ref)
		return err
	})
	if err != nil {
		return FundedLaneV1GrantSnapshot{}, err
	}
	snapshot.Committed = true
	publication.publish()
	return snapshot, nil
}

func (r *FundedLaneRuntimeV1) SnapshotGrant(ctx context.Context, ref PaidLaneV1GrantRef) (FundedLaneV1GrantSnapshot, error) {
	r = r.maintenanceRuntime()
	var snapshot FundedLaneV1GrantSnapshot
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		var err error
		snapshot, err = readFundedLaneV1GrantTx(tx, ref)
		return err
	})
	if err != nil {
		return FundedLaneV1GrantSnapshot{}, err
	}
	snapshot.Committed = true
	return snapshot, nil
}

func (r *FundedLaneRuntimeV1) StopGrant(ctx context.Context, ref PaidLaneV1GrantRef) (FundedLaneV1GrantSnapshot, error) {
	r = r.maintenanceRuntime()
	var snapshot FundedLaneV1GrantSnapshot
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		if _, err := stopBillingLaneV1GrantTx(tx, ref.binding()); err != nil {
			return err
		}
		var err error
		snapshot, err = readFundedLaneV1GrantTx(tx, ref)
		return err
	})
	if err != nil {
		return FundedLaneV1GrantSnapshot{}, err
	}
	snapshot.Committed = true
	return snapshot, nil
}

func (r *FundedLaneRuntimeV1) RenewGrant(ctx context.Context, ref PaidLaneV1GrantRef, previous, next int64) (FundedLaneV1GrantSnapshot, error) {
	r = r.maintenanceRuntime()
	var snapshot FundedLaneV1GrantSnapshot
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		if _, err := renewBillingLaneV1LeaseTx(tx, ref.binding(), previous, next); err != nil {
			return err
		}
		var err error
		snapshot, err = readFundedLaneV1GrantTx(tx, ref)
		return err
	})
	if err != nil {
		return FundedLaneV1GrantSnapshot{}, err
	}
	snapshot.Committed = true
	return snapshot, nil
}

// CloseGrant supports both never-used and used allocations. Neither lease
// expiry nor worker failure releases a hold. The exact stopped inventory and
// original funding, cancellation and usage receipts establish return authority.
func (r *FundedLaneRuntimeV1) CloseGrant(ctx context.Context, ref PaidLaneV1GrantRef, returnID, fundingID string) (FundedLaneV1CloseReceipt, error) {
	r = r.maintenanceRuntime()
	var result FundedLaneV1CloseReceipt
	var publication fundedLaneV1CounterPublication
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT newapi_funded_lane_control_v1.prepare_transfer(?,?,?,?,?,?,?)", "return", ref.UserID, ref.LaneID, ref.Epoch, returnID, 0, 0).Error; err != nil {
			return err
		}
		hasOwner, err := billingLaneV1ReturnHasRetainedOwnerTx(tx, ref.binding())
		if err != nil {
			return err
		}
		if !hasOwner {
			receipt, replayed, err := returnUnusedPaidLaneGrantV1Tx(tx, r.store.cap, ref.binding(), returnID, fundingID)
			if err != nil {
				return err
			}
			result = FundedLaneV1CloseReceipt{Grant: ref, ReturnID: returnID, FundingTransferID: fundingID,
				ReturnedQuota: receipt.Amount, Replayed: replayed}
			publication, err = fundedLaneV1TransferPublicationTx(tx, ref)
			return err
		}
		receipt, replayed, err := closeUsedPaidLaneGrantV1Tx(tx, r.store.cap, ref.binding(), returnID, fundingID)
		if err != nil {
			return err
		}
		result = FundedLaneV1CloseReceipt{Grant: ref, ReturnID: returnID, FundingTransferID: fundingID,
			ReturnedQuota: receipt.Amount, SpentQuota: receipt.Spent, SettledRequests: receipt.SettledRequests,
			CancelledRequests: receipt.CancelledRequests, InventoryDigest: receipt.InventoryDigest, Replayed: replayed}
		publication, err = fundedLaneV1TransferPublicationTx(tx, ref)
		return err
	})
	if err != nil {
		return FundedLaneV1CloseReceipt{}, err
	}
	result.Committed = true
	publication.publish()
	return result, nil
}

func readFundedLaneV1GrantTx(tx *gorm.DB, ref PaidLaneV1GrantRef) (FundedLaneV1GrantSnapshot, error) {
	if !ref.binding().valid() {
		return FundedLaneV1GrantSnapshot{}, errBillingLaneV1Owner
	}
	var stored fundedLaneV1StoredGrant
	if err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Take(&stored).Error; err != nil {
		return FundedLaneV1GrantSnapshot{}, err
	}
	return snapshotFundedLaneV1Grant(stored, ref)
}

type fundedLaneV1StoredGrant struct {
	Grant             billingLaneV1Grant `gorm:"embedded"`
	FundingTransferID string
	MaxPending        int
	MaxReservedQuota  int
}

func snapshotFundedLaneV1Grant(stored fundedLaneV1StoredGrant, ref PaidLaneV1GrantRef) (FundedLaneV1GrantSnapshot, error) {
	g := stored.Grant
	if !g.valid() || !g.Binding.same(ref.binding()) || stored.MaxPending < 1 || stored.MaxReservedQuota < 1 {
		return FundedLaneV1GrantSnapshot{}, errBillingLaneV1Owner
	}
	return FundedLaneV1GrantSnapshot{Grant: ref, FundingTransferID: stored.FundingTransferID, PaidBudget: g.PaidBudget, KeyBudget: g.KeyBudget,
		PaidAvailable: g.PaidAvailable, KeyAvailable: g.KeyAvailable, Held: g.Held, Spent: g.Spent, PaidReturned: g.PaidReturned,
		KeyReturned: g.KeyReturned, OpenRequests: g.OpenRequests, Phase: g.Phase, LeaseExpiresAt: g.LeaseExpiresAt,
		Limits: FundedLaneV1GrantLimits{MaxPending: stored.MaxPending, MaxReservedQuota: stored.MaxReservedQuota}}, nil
}

func fundedLaneV1GrantRef(b billingLaneV1Binding) PaidLaneV1GrantRef {
	return PaidLaneV1GrantRef{LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation, UserID: b.UserID, TokenID: b.TokenID,
		TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision}
}

// ActiveGrants is a selection hint, never reserve or send authority. Multiple
// slots for one original finite Key remain distinct grants and original owners.
func (r *FundedLaneRuntimeV1) ActiveGrants(ctx context.Context, userID, tokenID int, fingerprint string) ([]FundedLaneV1GrantSnapshot, error) {
	if userID < 1 || tokenID < 1 || !billingLaneV1Fingerprint.MatchString(fingerprint) {
		return nil, errBillingLaneV1Owner
	}
	var result []FundedLaneV1GrantSnapshot
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		var grants []fundedLaneV1StoredGrant
		if err := tx.Table("public.billing_lane_grants_v1").Where("user_id=? AND token_id=? AND token_fingerprint=? AND phase='open' AND lease_expires_at>floor(extract(epoch FROM clock_timestamp()))::bigint", userID, tokenID, fingerprint).Order("lane_id,funding_epoch").Limit(65).Find(&grants).Error; err != nil {
			return err
		}
		if len(grants) > 64 {
			return ErrFundedLaneV1Capacity
		}
		for _, g := range grants {
			s, err := snapshotFundedLaneV1Grant(g, fundedLaneV1GrantRef(g.Grant.Binding))
			if err != nil {
				return err
			}
			result = append(result, s)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range result {
		result[i].Committed = true
	}
	return result, nil
}

// RecoveryOwners scans durable original identity in bounded pages. A missing
// owner or a failed scan never proves rollback. Observed owners can settle;
// dispatched/unknown/review owners retain their funding until trusted evidence.
func (r *FundedLaneRuntimeV1) RecoveryOwners(ctx context.Context, afterRequestID string, limit int) ([]PaidLaneV1Receipt, error) {
	r = r.maintenanceRuntime()
	if limit < 1 || limit > 256 || len(afterRequestID) > 64 {
		return nil, errBillingLaneV1Owner
	}
	var result []PaidLaneV1Receipt
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		var owners []billingLaneV1Owner
		if err := tx.Table("public.billing_finalizations").Where("source=? AND request_id>? AND state IN ('lane_held_v1','lane_dispatched_v1','lane_unknown_v1','lane_observed_v1','lane_review_v1')", billingLaneV1Source, afterRequestID).Order("request_id").Limit(limit).Find(&owners).Error; err != nil {
			return err
		}
		for _, o := range owners {
			q, d, err := paidlanequote.Canonicalize(o.Quote)
			if err != nil {
				return err
			}
			if o.SourceHeld < 1 || o.SourceHeld > math.MaxInt32 {
				return errBillingLaneV1Owner
			}
			ref := PaidLaneV1OwnerRef{RequestID: o.RequestID, LaneID: o.LaneID, Epoch: o.Epoch, Generation: o.Generation, UserID: o.UserID, TokenID: o.TokenID,
				TokenFingerprint: o.TokenFingerprint, TokenRevision: o.TokenRevision, UserAuthVersion: o.UserAuthVersion, UserRevision: o.UserRevision, QuoteDigest: d, Reserved: o.SourceHeld}
			if !ref.valid() {
				return errBillingLaneV1Owner
			}
			result = append(result, PaidLaneV1Receipt{Owner: ref, Quote: q, State: o.State, Actual: o.ActualQuota, Replayed: true})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range result {
		result[i].Committed = true
	}
	return result, nil
}

// RecoverSettlement uses the independent maintenance pool; it consumes only
// original persisted evidence and cannot mint a transport attempt.
func (r *FundedLaneRuntimeV1) RecoverSettlement(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	return r.maintenanceRuntime().Settle(ctx, ref)
}
