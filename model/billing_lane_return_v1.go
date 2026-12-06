package model

import (
	"crypto/subtle"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only a stopped, never-used allocation can be returned by this first adapter.
// Any owner row (even refunded/settled), unknown delivery, or spent amount makes
// it ineligible. Runtime construction, cache publication and general drain stay
// sealed. Success prepares a transaction; it is never a COMMIT acknowledgement.
type billingLaneV1Return struct {
	ReturnID           string               `gorm:"column:return_id;primaryKey"`
	Binding            billingLaneV1Binding `gorm:"embedded"`
	FundingTransferID  string
	Amount             int
	PaidBefore         int
	PaidAfter          int
	KeyRemainingBefore int
	KeyRemainingAfter  int
	KeyUsed            int
	LedgerOperationID  int
}

func billingLaneV1ReturnEntry(b billingLaneV1Binding, id string, amount int) LedgerEntry {
	return LedgerEntry{UserId: b.UserID, Account: AccountPaid, Delta: amount, Reason: "lane_unused_return_v1",
		ReferenceType: "lane_unused_return", ReferenceId: id, IdempotencyKey: "lane:unused-return:v1:" + id}
}

// The stored return header is exact historical evidence. Its amount cannot be
// relabeled to fit an unrelated operation or normalize a malformed Key delta.
func billingLaneV1ReturnReceiptMatches(r billingLaneV1Return, b billingLaneV1Binding, fundingID string) bool {
	if !r.Binding.same(b) || !billingLaneV1ID.MatchString(r.ReturnID) ||
		!billingLaneV1ID.MatchString(fundingID) || r.FundingTransferID != fundingID ||
		r.Amount <= 0 || r.Amount > common.MaxQuota || r.LedgerOperationID <= 0 {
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

func billingLaneV1ReturnCreditMatches(r billingLaneV1Return, op *BalanceLedgerOperation, rows []BalanceLedger) bool {
	entry := billingLaneV1ReturnEntry(r.Binding, r.ReturnID, r.Amount)
	if len(rows) != 1 || !verifyReplay(op, entry, ledgerOpCredit) || op.Id != r.LedgerOperationID ||
		op.IdempotencyKey != entry.IdempotencyKey || op.TotalBefore != r.PaidBefore || op.TotalAfter != r.PaidAfter {
		return false
	}
	row := rows[0]
	return row.Id > 0 && row.OperationId == op.Id && row.IdempotencyKey == entry.IdempotencyKey &&
		row.UserId == r.Binding.UserID && row.Account == string(AccountPaid) && row.Delta == r.Amount &&
		row.BalanceBefore == r.PaidBefore && row.BalanceAfter == r.PaidAfter &&
		row.TotalBefore == op.TotalBefore && row.TotalAfter == op.TotalAfter &&
		row.ReferenceType == entry.ReferenceType && row.ReferenceId == entry.ReferenceId &&
		row.Reason == entry.Reason && row.OperatorId == 0 && row.RequestId == ""
}

// Reuse the full immutable original payer/finite-Key allocation proof for both
// preparation and replay. Its success can never authorize a new credit.
func billingLaneV1ReturnFundingMatches(g billingLaneV1Grant, linkedFunding string, f billingLaneV1Transfer, op *BalanceLedgerOperation, rows []BalanceLedger) bool {
	if op == nil {
		return false
	}
	_, err := deriveOfflinePaidFundingWalletIdentityV2(billingLaneFundingIdentityV2Evidence{
		Grant: g, LinkedFundingID: linkedFunding, Funding: f, FundingOperation: *op, FundingRows: rows,
	})
	return err == nil
}

// All records read here are immutable (including a drained grant). This is a
// read-only exact-parameter replay, independent of current/replacement Keys.
func verifyBillingLaneV1ReturnReplayTx(tx *gorm.DB, receipt billingLaneV1Return, b billingLaneV1Binding, fundingID string) error {
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	if !billingLaneV1ReturnReceiptMatches(receipt, b, fundingID) {
		return errBillingLaneV1Owner
	}
	var stored struct {
		Grant             billingLaneV1Grant `gorm:"embedded"`
		FundingTransferID string
	}
	if err := fresh().Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Take(&stored).Error; err != nil {
		return err
	}
	grant := stored.Grant
	if !grant.valid() || !grant.Binding.same(b) || stored.FundingTransferID != fundingID ||
		grant.Phase != "drained" || grant.Spent != 0 || grant.PaidReturned != receipt.Amount || grant.KeyReturned != receipt.Amount {
		return errBillingLaneV1Owner
	}
	// A historical never-used return cannot coexist with any original owner,
	// even when aggregate spent is zero (a cancellation is still history).
	hasOwner, err := billingLaneV1ReturnHasRetainedOwnerTx(fresh(), b)
	if err != nil {
		return err
	}
	if hasOwner {
		return errBillingLaneV1Owner
	}
	var funding billingLaneV1Transfer
	if err := fresh().Table("public.billing_lane_transfers_v1").Where("transfer_id=?", fundingID).Take(&funding).Error; err != nil {
		return err
	}
	fundingOp, fundingRows, err := loadLedgerOperation(fresh(), billingLaneV1FundingEntry(b, fundingID, funding.Amount).IdempotencyKey)
	if err != nil {
		return err
	}
	if !billingLaneV1ReturnFundingMatches(grant, stored.FundingTransferID, funding, fundingOp, fundingRows) {
		return errBillingLaneV1Owner
	}
	returnOp, returnRows, err := loadLedgerOperation(fresh(), billingLaneV1ReturnEntry(b, receipt.ReturnID, receipt.Amount).IdempotencyKey)
	if err != nil {
		return err
	}
	if !billingLaneV1ReturnCreditMatches(receipt, returnOp, returnRows) {
		return errBillingLaneV1Owner
	}
	return nil
}

func billingLaneV1ReturnHasRetainedOwnerTx(tx *gorm.DB, b billingLaneV1Binding) (bool, error) {
	var found bool
	err := tx.Raw("SELECT EXISTS(SELECT 1 FROM public.billing_finalizations WHERE lane_id_v1=? AND lane_epoch_v1=?)", b.LaneID, b.Epoch).Scan(&found).Error
	return found, err
}

func returnUnusedPaidLaneGrantV1Tx(tx *gorm.DB, cap billingLaneV1LabCapability, b billingLaneV1Binding, returnID, fundingID string) (billingLaneV1Return, bool, error) {
	var receipt billingLaneV1Return
	if !cap.isolatedFixture || tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun || tx.Error != nil || tx.DisableNestedTransaction || common.RedisEnabled {
		return receipt, false, errBillingLaneV1Sealed
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return receipt, false, errBillingLaneV1Sealed
	}
	if !b.valid() || !billingLaneV1ID.MatchString(returnID) || !billingLaneV1ID.MatchString(fundingID) {
		return receipt, false, errBillingLaneV1Plan
	}
	var isolated bool
	if err := tx.Raw("SELECT left(current_database(),20) = 'newapi_lane_fixture_' AND coalesce(current_setting('lane_v1.fixture_mode',true),'')='isolated'").Scan(&isolated).Error; err != nil {
		return receipt, false, err
	}
	if !isolated {
		return receipt, false, errBillingLaneV1Sealed
	}
	replayed := false
	err := withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		locked := func() *gorm.DB { return fresh().Clauses(clause.Locking{Strength: "UPDATE"}) }
		if err := fresh().Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		// A committed acknowledgement is historical, not a new transfer. Resolve
		// immutable evidence before consulting current user/Key lifecycle state.
		result := fresh().Table("public.billing_lane_returns_v1").Where("return_id=?", returnID).Take(&receipt)
		if result.Error == nil {
			if err := verifyBillingLaneV1ReturnReplayTx(inner, receipt, b, fundingID); err != nil {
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
		var token Token
		// Restore only the original finite budget. The same stored fingerprint
		// may survive a legacy edit to unlimited mode. Require explicit FALSE
		// in the locked row: a nullable mode is not proof of a finite Key.
		if err := locked().Unscoped().Where("unlimited_quota IS FALSE").First(&token, b.TokenID).Error; err != nil {
			return err
		}
		// Never redirect capacity to a replacement Key. Revoked/expired finite
		// Keys can receive their own capacity without regaining usable status.
		if token.UserId != b.UserID || subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(b.TokenFingerprint)) != 1 {
			return errBillingLaneV1Owner
		}
		var control billingLaneV1Control
		if err := locked().Table("public.billing_lane_controls_v1").Where("lane_id=?", b.LaneID).Take(&control).Error; err != nil {
			return err
		}
		if control.UserID != b.UserID || control.TokenID != b.TokenID || control.TokenFingerprint != b.TokenFingerprint || control.LastEpoch < b.Epoch || control.LastGeneration < b.Generation {
			return errBillingLaneV1Owner
		}
		grant, err := lockBillingLaneV1GrantTx(inner, b)
		if err != nil {
			return err
		}
		var funding billingLaneV1Transfer
		if err = locked().Table("public.billing_lane_transfers_v1").Where("transfer_id=?", fundingID).Take(&funding).Error; err != nil {
			return err
		}
		if !funding.Binding.same(b) || funding.Amount != grant.PaidBudget || funding.Amount != grant.KeyBudget {
			return errBillingLaneV1Owner
		}
		expectedSignature, err := billingLaneV1FundingSignature(b, fundingID, funding.Amount, funding.InitialLeaseExpiresAt)
		if err != nil || funding.Signature != expectedSignature {
			return errBillingLaneV1Owner
		}
		var linkedFunding string
		if err = fresh().Table("public.billing_lane_grants_v1").Select("funding_transfer_id").Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Scan(&linkedFunding).Error; err != nil {
			return err
		}
		if linkedFunding != fundingID {
			return errBillingLaneV1Owner
		}
		// A nonlocking existence read cannot invert request-owner -> grant order.
		// The grant is already locked and stopped. Every future reserve adapter must
		// lock this same grant and reject stopped/drained before inserting an owner.
		hasOwner, err := billingLaneV1ReturnHasRetainedOwnerTx(fresh(), b)
		if err != nil {
			return err
		}
		if hasOwner || grant.Held != 0 || grant.Spent != 0 || grant.OpenRequests != 0 {
			return errBillingLaneV1Plan
		}
		original, rows, err := loadLedgerOperation(locked(), "lane:allocation:v1:"+fundingID)
		if err != nil {
			return err
		}
		if !billingLaneV1ReturnFundingMatches(grant, linkedFunding, funding, original, rows) {
			return errBillingLaneV1Owner
		}
		// Initial credit requires the current generation, but a committed old return
		// can be replayed above after a later generation without touching any money.
		if control.LastEpoch != b.Epoch || control.LastGeneration != b.Generation || grant.Phase != "stopped" || grant.PaidAvailable != funding.Amount || grant.KeyAvailable != funding.Amount || user.DeletedAt.Valid || user.QuotaBonus != 0 || user.QuotaReward != 0 || user.QuotaPaid != user.Quota || user.QuotaPaid < 0 || token.RemainQuota < 0 || token.UsedQuota < 0 || token.UsedQuota > common.MaxWalletQuota || funding.Amount > common.MaxWalletQuota-user.QuotaPaid || funding.Amount > common.MaxWalletQuota-token.RemainQuota {
			return errBillingLaneV1Plan
		}
		planned, err := planBillingLaneV1Drain(grant)
		if err != nil {
			return err
		}
		ledger, err := CreditQuotaTx(inner, billingLaneV1ReturnEntry(b, returnID, funding.Amount))
		if err != nil {
			return err
		}
		if ledger.Replayed || len(ledger.Rows) != 1 || ledger.Rows[0].Account != string(AccountPaid) || ledger.Rows[0].Delta != funding.Amount || ledger.Rows[0].BalanceBefore != user.QuotaPaid || ledger.Rows[0].BalanceAfter != user.QuotaPaid+funding.Amount {
			return errBillingLaneV1Owner
		}
		nextRemaining := token.RemainQuota + funding.Amount
		changed := fresh().Unscoped().Model(&Token{}).Where("id=? AND user_id=? AND cache_revision=? AND remain_quota=? AND used_quota=? AND unlimited_quota IS FALSE", token.Id, b.UserID, token.CacheRevision, token.RemainQuota, token.UsedQuota).Update("remain_quota", nextRemaining)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Owner
		}
		receipt = billingLaneV1Return{ReturnID: returnID, Binding: b, FundingTransferID: fundingID, Amount: funding.Amount, PaidBefore: user.QuotaPaid, PaidAfter: user.QuotaPaid + funding.Amount, KeyRemainingBefore: token.RemainQuota, KeyRemainingAfter: nextRemaining, KeyUsed: token.UsedQuota, LedgerOperationID: ledger.Rows[0].OperationId}
		if err = fresh().Table("public.billing_lane_returns_v1").Create(&receipt).Error; err != nil {
			return err
		}
		changed = fresh().Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=? AND holder_generation=? AND phase='stopped'", b.LaneID, b.Epoch, b.Generation).Updates(map[string]any{"phase": planned.Phase, "paid_available": planned.PaidAvailable, "key_available": planned.KeyAvailable, "paid_returned": planned.PaidReturned, "key_returned": planned.KeyReturned})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Owner
		}
		return nil
	})
	if err != nil {
		return billingLaneV1Return{}, false, err
	}
	return receipt, replayed, nil
}
