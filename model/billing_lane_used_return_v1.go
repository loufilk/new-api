package model

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
)

// This identity names an allocation, not a request, current credential, or a
// transferable balance. The store remains sealed and has no runtime factory.
type PaidLaneV1GrantRef struct {
	LaneID                         string
	Epoch, Generation              int64
	UserID, TokenID                int
	TokenFingerprint               string `json:"-"`
	TokenRevision, UserAuthVersion int64
	UserRevision                   int64
}

func (r PaidLaneV1GrantRef) binding() billingLaneV1Binding {
	return billingLaneV1Binding{LaneID: r.LaneID, Epoch: r.Epoch, Generation: r.Generation,
		UserID: r.UserID, TokenID: r.TokenID, TokenFingerprint: r.TokenFingerprint,
		TokenRevision: r.TokenRevision, UserAuthVersion: r.UserAuthVersion, UserRevision: r.UserRevision}
}

type billingLaneV1UsedReturn struct {
	ReturnID           string               `gorm:"column:return_id;primaryKey"`
	Binding            billingLaneV1Binding `gorm:"embedded"`
	FundingTransferID  string
	Amount             int
	Spent              int
	SettledRequests    int
	CancelledRequests  int
	InventoryDigest    string
	PaidBefore         int
	PaidAfter          int
	KeyRemainingBefore int
	KeyRemainingAfter  int
	KeyUsed            int
	LedgerOperationID  *int
}

// A zero remainder has a durable closure receipt and no wallet operation.
// Committed means this store's outer COMMIT was acknowledged. A missing ACK
// returns no receipt; retry the SAME return ID and original grant to confirm.
type PaidLaneV1UsedReturnReceipt struct {
	Grant               PaidLaneV1GrantRef
	ReturnID            string
	FundingTransferID   string
	ReturnedQuota       int
	SpentQuota          int
	SettledRequests     int
	CancelledRequests   int
	InventoryDigest     string
	Committed, Replayed bool
}

func billingLaneV1UsedReturnEntry(b billingLaneV1Binding, id string, amount int) LedgerEntry {
	return LedgerEntry{UserId: b.UserID, Account: AccountPaid, Delta: amount, Reason: "lane_used_return_v1",
		ReferenceType: "lane_used_return", ReferenceId: id, IdempotencyKey: "lane:used-return:v1:" + id}
}

func (r billingLaneV1UsedReturn) matches(b billingLaneV1Binding, returnID, fundingID string) bool {
	if !r.Binding.same(b) || !billingLaneV1ID.MatchString(returnID) || !billingLaneV1ID.MatchString(fundingID) ||
		r.ReturnID != returnID || r.FundingTransferID != fundingID || !billingLaneV1Fingerprint.MatchString(r.InventoryDigest) ||
		r.Amount < 0 || r.Amount > common.MaxQuota || r.Spent < 0 || r.Spent > common.MaxQuota ||
		r.SettledRequests < 0 || r.CancelledRequests < 0 ||
		r.SettledRequests > billingLaneV1UsedInventoryMax || r.CancelledRequests > billingLaneV1UsedInventoryMax ||
		r.SettledRequests+r.CancelledRequests < 1 || r.SettledRequests+r.CancelledRequests > billingLaneV1UsedInventoryMax ||
		(r.Amount == 0) != (r.LedgerOperationID == nil) || (r.LedgerOperationID != nil && *r.LedgerOperationID <= 0) {
		return false
	}
	for _, n := range []int{r.PaidBefore, r.PaidAfter, r.KeyRemainingBefore, r.KeyRemainingAfter, r.KeyUsed} {
		if n < 0 || n > common.MaxWalletQuota {
			return false
		}
	}
	return int64(r.PaidAfter)-int64(r.PaidBefore) == int64(r.Amount) &&
		int64(r.KeyRemainingAfter)-int64(r.KeyRemainingBefore) == int64(r.Amount)
}

// Hash the fully revalidated, persisted terminal cohort in stable order. This
// compares historical evidence on replay; a supplied digest is never accepted
// as authorization. Current control highwater and balances are not evidence of
// a previous return and are deliberately absent from this immutable identity.
func billingLaneV1TerminalInventoryDigest(s billingLaneV1UsedPaidInventory) (string, error) {
	owners := slices.Clone(s.Owners)
	for i := range owners {
		canonical, _, err := paidlanequote.Canonicalize(owners[i].Quote)
		if err != nil {
			return "", errBillingLaneV1UsedInventory
		}
		owners[i].Quote = canonical
	}
	slices.SortFunc(owners, func(a, b billingLaneV1Owner) int { return cmp.Compare(a.RequestID, b.RequestID) })
	usage := slices.Clone(s.Usage)
	slices.SortFunc(usage, func(a, b billingLaneV1UsageEvidence) int { return cmp.Compare(a.RequestID, b.RequestID) })
	settlements := slices.Clone(s.Settlements)
	slices.SortFunc(settlements, func(a, b billingLaneV1SettlementEvent) int { return cmp.Compare(a.RequestID, b.RequestID) })
	cancellations := slices.Clone(s.Cancellations)
	slices.SortFunc(cancellations, func(a, b billingLaneV1CancellationEvent) int { return cmp.Compare(a.RequestID, b.RequestID) })
	raw, err := common.Marshal(struct {
		Version       int
		Binding       billingLaneV1Binding
		FundingID     string
		Budget, Spent int
		Owners        []billingLaneV1Owner
		Usage         []billingLaneV1UsageEvidence
		Settlements   []billingLaneV1SettlementEvent
		Cancellations []billingLaneV1CancellationEvent
	}{1, s.Grant.Binding, s.LinkedFundingID, s.Grant.PaidBudget, s.Grant.Spent, owners, usage, settlements, cancellations})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func verifyBillingLaneV1UsedReturnCreditTx(tx *gorm.DB, r billingLaneV1UsedReturn) error {
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	entry := billingLaneV1UsedReturnEntry(r.Binding, r.ReturnID, r.Amount)
	var operations []BalanceLedgerOperation
	query := fresh().Model(&BalanceLedgerOperation{}).Where("idempotency_key=?", entry.IdempotencyKey)
	if r.LedgerOperationID != nil {
		query = query.Or("id=?", *r.LedgerOperationID)
	}
	if err := query.Limit(2).Find(&operations).Error; err != nil {
		return err
	}
	var rows []BalanceLedger
	query = fresh().Model(&BalanceLedger{}).Where("idempotency_key=? OR (reference_type=? AND reference_id=?)", entry.IdempotencyKey, entry.ReferenceType, entry.ReferenceId)
	if r.LedgerOperationID != nil {
		query = query.Or("operation_id=?", *r.LedgerOperationID)
	}
	if err := query.Limit(2).Find(&rows).Error; err != nil {
		return err
	}
	if r.Amount == 0 {
		if len(operations) != 0 || len(rows) != 0 {
			return errBillingLaneV1Owner
		}
		return nil
	}
	if r.LedgerOperationID == nil || len(operations) != 1 || len(rows) != 1 {
		return errBillingLaneV1Owner
	}
	op, row := operations[0], rows[0]
	if op.Id != *r.LedgerOperationID || !verifyReplay(&op, entry, ledgerOpCredit) || op.IdempotencyKey != entry.IdempotencyKey ||
		op.TotalBefore != r.PaidBefore || op.TotalAfter != r.PaidAfter ||
		row.Id <= 0 || row.OperationId != op.Id || row.IdempotencyKey != entry.IdempotencyKey || row.UserId != r.Binding.UserID ||
		row.Account != string(AccountPaid) || row.Delta != r.Amount || row.BalanceBefore != r.PaidBefore || row.BalanceAfter != r.PaidAfter ||
		row.TotalBefore != op.TotalBefore || row.TotalAfter != op.TotalAfter || row.ReferenceType != entry.ReferenceType ||
		row.ReferenceId != entry.ReferenceId || row.Reason != entry.Reason || row.OperatorId != 0 || row.RequestId != "" {
		return errBillingLaneV1Owner
	}
	return nil
}

func verifyBillingLaneV1UsedReturnReplayTx(tx *gorm.DB, r billingLaneV1UsedReturn, b billingLaneV1Binding, returnID, fundingID string) error {
	if !r.matches(b, returnID, fundingID) {
		return errBillingLaneV1Owner
	}
	s, err := readBillingLaneV1TerminalInventory(tx.Session(&gorm.Session{NewDB: true}), b)
	if err != nil || s.Grant.Phase != "drained" || s.LinkedFundingID != fundingID ||
		s.Grant.PaidReturned != r.Amount || s.Grant.KeyReturned != r.Amount || s.Grant.Spent != r.Spent {
		return errBillingLaneV1Owner
	}
	s.ClaimedRequestIDs, err = observedBillingLaneV1OwnerIDs(s.Owners, b)
	if err != nil {
		return err
	}
	assessment, err := assessBillingLaneV1TerminalInventory(s, s.Grant.PaidReturned, s.Grant.KeyReturned)
	if err != nil || assessment.SettledRequests != r.SettledRequests || assessment.NeverDispatchedCancellations != r.CancelledRequests {
		return errBillingLaneV1Owner
	}
	digest, err := billingLaneV1TerminalInventoryDigest(s)
	if err != nil || digest != r.InventoryDigest {
		return errBillingLaneV1Owner
	}
	return verifyBillingLaneV1UsedReturnCreditTx(tx, r)
}

// One grant, one outer transaction. Namespace -> original user -> original
// finite Key -> control -> grant. Never lock a request owner after the grant:
// stopped admission plus immutable terminal rows provide a stable inventory.
// No cached/readback assessment is accepted. Unknown or unaccounted owners
// prevent closure even if aggregate counters have been corrupted to zero.
func closeUsedPaidLaneGrantV1Tx(tx *gorm.DB, cap billingLaneV1LabCapability, b billingLaneV1Binding, returnID, fundingID string) (billingLaneV1UsedReturn, bool, error) {
	if err := requireBillingLaneV1AuthorityTx(tx, cap); err != nil {
		return billingLaneV1UsedReturn{}, false, err
	}
	if !b.valid() || !billingLaneV1ID.MatchString(returnID) || !billingLaneV1ID.MatchString(fundingID) {
		return billingLaneV1UsedReturn{}, false, errBillingLaneV1Owner
	}
	var receipt billingLaneV1UsedReturn
	replayed := false
	err := withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		locked := func() *gorm.DB { return lockForUpdate(fresh()) }
		if err := fresh().Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		if err := fresh().Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		result := fresh().Table("public.billing_lane_used_returns_v1").Where("return_id=?", returnID).Take(&receipt)
		if result.Error == nil {
			if err := verifyBillingLaneV1UsedReturnReplayTx(inner, receipt, b, returnID, fundingID); err != nil {
				return err
			}
			replayed = true
			return nil
		}
		if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return result.Error
		}
		var user User
		if err := locked().Unscoped().First(&user, b.UserID).Error; err != nil {
			return err
		}
		RecordBillingRootLock(inner.Statement.Context, true)
		var token Token
		if err := locked().Unscoped().Where("unlimited_quota IS FALSE").First(&token, b.TokenID).Error; err != nil {
			return err
		}
		RecordBillingRootLock(inner.Statement.Context, false)
		if user.DeletedAt.Valid || user.QuotaBonus != 0 || user.QuotaReward != 0 || user.QuotaPaid != user.Quota ||
			token.UserId != b.UserID || subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(b.TokenFingerprint)) != 1 {
			return errBillingLaneV1Owner
		}
		for _, n := range []int{user.QuotaPaid, token.RemainQuota, token.UsedQuota} {
			if n < 0 || n > common.MaxWalletQuota {
				return errBillingLaneV1Plan
			}
		}
		var control billingLaneV1Control
		if err := locked().Table("public.billing_lane_controls_v1").Where("lane_id=?", b.LaneID).Take(&control).Error; err != nil {
			return err
		}
		if control.LastEpoch != b.Epoch || control.LastGeneration != b.Generation {
			return errBillingLaneV1Owner
		}
		grant, err := lockBillingLaneV1GrantTx(inner, b)
		if err != nil || grant.Phase != "stopped" || grant.Held != 0 || grant.OpenRequests != 0 {
			return errBillingLaneV1Plan
		}
		inventory, err := readStoppedBillingLaneV1Inventory(fresh(), b)
		if err != nil || inventory.Grant != grant || inventory.LinkedFundingID != fundingID {
			return errBillingLaneV1Owner
		}
		assessment, err := assessObservedBillingLaneV1Inventory(inventory)
		if err != nil || assessment.ObservedPaidRemainder != assessment.ObservedKeyRemainder {
			return errBillingLaneV1UsedInventory
		}
		amount := assessment.ObservedPaidRemainder
		if amount > common.MaxWalletQuota-user.QuotaPaid || amount > common.MaxWalletQuota-token.RemainQuota {
			return errBillingLaneV1Plan
		}
		digest, err := billingLaneV1TerminalInventoryDigest(inventory)
		if err != nil {
			return err
		}
		planned, err := planBillingLaneV1Drain(grant)
		if err != nil {
			return err
		}
		receipt = billingLaneV1UsedReturn{ReturnID: returnID, Binding: b, FundingTransferID: fundingID,
			Amount: amount, Spent: assessment.ObservedSpent, SettledRequests: assessment.SettledRequests,
			CancelledRequests: assessment.NeverDispatchedCancellations, InventoryDigest: digest,
			PaidBefore: user.QuotaPaid, PaidAfter: user.QuotaPaid + amount,
			KeyRemainingBefore: token.RemainQuota, KeyRemainingAfter: token.RemainQuota + amount, KeyUsed: token.UsedQuota}
		if amount > 0 {
			ledger, err := CreditQuotaTx(inner, billingLaneV1UsedReturnEntry(b, returnID, amount))
			if err != nil {
				return err
			}
			if ledger.Replayed || len(ledger.Rows) != 1 {
				return errBillingLaneV1Owner
			}
			operationID := ledger.Rows[0].OperationId
			receipt.LedgerOperationID = &operationID
			changed := fresh().Unscoped().Model(&Token{}).
				Where("id=? AND user_id=? AND cache_revision=? AND remain_quota=? AND used_quota=? AND unlimited_quota IS FALSE", token.Id, b.UserID, token.CacheRevision, token.RemainQuota, token.UsedQuota).
				Update("remain_quota", receipt.KeyRemainingAfter)
			if changed.Error != nil {
				return changed.Error
			}
			if changed.RowsAffected != 1 {
				return errBillingLaneV1Owner
			}
		}
		if !receipt.matches(b, returnID, fundingID) {
			return errBillingLaneV1Owner
		}
		if err := verifyBillingLaneV1UsedReturnCreditTx(inner, receipt); err != nil {
			return err
		}
		if err := fresh().Table("public.billing_lane_used_returns_v1").Create(&receipt).Error; err != nil {
			return err
		}
		changed := fresh().Table("public.billing_lane_grants_v1").
			Where("lane_id=? AND funding_epoch=? AND holder_generation=? AND phase='stopped'", b.LaneID, b.Epoch, b.Generation).
			Where("held=0 AND open_requests=0 AND spent=? AND paid_available=? AND key_available=?", grant.Spent, grant.PaidAvailable, grant.KeyAvailable).
			Updates(map[string]any{"phase": planned.Phase, "paid_available": 0, "key_available": 0,
				"paid_returned": planned.PaidReturned, "key_returned": planned.KeyReturned})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		return nil
	})
	if err != nil {
		return billingLaneV1UsedReturn{}, false, err
	}
	return receipt, replayed, nil
}

// CloseUsedGrant does not stop a live grant, settle unknown owners, dispatch,
// migrate schema, or enable lanes. The existing sealed store capability is
// required. It returns only unused prefunding and preserves every owner/event.
func (s *PaidLaneV1Store) CloseUsedGrant(ctx context.Context, grant PaidLaneV1GrantRef, returnID, fundingID string) (PaidLaneV1UsedReturnReceipt, error) {
	if err := s.validateDatabase(ctx); err != nil {
		return PaidLaneV1UsedReturnReceipt{}, err
	}
	var record billingLaneV1UsedReturn
	var replayed bool
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		var err error
		record, replayed, err = closeUsedPaidLaneGrantV1Tx(tx, s.cap, grant.binding(), returnID, fundingID)
		return err
	})
	if err != nil {
		return PaidLaneV1UsedReturnReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return PaidLaneV1UsedReturnReceipt{}, err
	}
	return PaidLaneV1UsedReturnReceipt{Grant: grant, ReturnID: record.ReturnID, FundingTransferID: record.FundingTransferID,
		ReturnedQuota: record.Amount, SpentQuota: record.Spent, SettledRequests: record.SettledRequests,
		CancelledRequests: record.CancelledRequests, InventoryDigest: record.InventoryDigest, Committed: true, Replayed: replayed}, nil
}
