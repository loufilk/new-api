package model

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const BillingWalletRefundBatchLimit = 8

// BillingWalletRefundBatchItem carries the original receipt and already
// committed measured intent. It cannot create a hold or authorize new work.
type BillingWalletRefundBatchItem struct {
	Receipt  BillingFinalization
	Actual   int
	Recovery BillingSettlementRecovery
}

type billingWalletRefundBatchFailure struct {
	cause     error
	splitSafe bool
}

func (e *billingWalletRefundBatchFailure) Error() string { return e.cause.Error() }
func (e *billingWalletRefundBatchFailure) Unwrap() error { return e.cause }

// BillingWalletRefundBatchCanSplit permits one bounded retry with the same
// durable identities after a known rollback or an exact owner reconciliation.
// It never permits an alternate funding callback or a replacement request ID.
func BillingWalletRefundBatchCanSplit(err error) bool {
	var failure *billingWalletRefundBatchFailure
	return errors.As(err, &failure) && failure.splitSafe
}

type billingWalletRefundBatchPlan struct {
	item     BillingWalletRefundBatchItem
	recovery string
	owner    BillingFinalization
	entry    LedgerEntry
	header   BalanceLedgerOperation
	row      BalanceLedger
}

// SettleMeasuredWalletRefundBatch commits at most eight paid-only refunds for
// one user. Every input must already have its exact measured recovery intent in
// PostgreSQL. All owner rows are locked before the shared user row; no external
// accounting callback executes in this transaction. Replayed owners contribute
// no money, counters or projection events and return no hydration result.
func SettleMeasuredWalletRefundBatch(ctx context.Context, items []BillingWalletRefundBatchItem) (map[string]BillingWalletRefundSettlement, error) {
	if ctx == nil {
		return nil, billingRefundReviewError("receipt_invalid", "missing wallet refund batch context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ordinaryBillingAdmissionMainPool(DB) == nil || len(items) == 0 || len(items) > BillingWalletRefundBatchLimit {
		return nil, billingRefundReviewError("receipt_invalid", "invalid measured wallet refund batch")
	}
	plans := make(map[string]*billingWalletRefundBatchPlan, len(items))
	ids := make([]string, 0, len(items))
	userID := items[0].Receipt.UserID
	for _, item := range items {
		r := item.Receipt
		if err := item.Recovery.validate(r); err != nil {
			return nil, &billingWalletRefundBatchFailure{cause: err, splitSafe: true}
		}
		if r.UserID != userID || r.Source != "wallet" || r.PreConsumed <= 0 || r.SourceHeld != r.PreConsumed ||
			r.TokenID <= 0 || r.TokenHeld != r.PreConsumed || r.Paid != r.SourceHeld || r.Bonus != 0 || r.Reward != 0 ||
			item.Actual < 0 || item.Actual >= r.PreConsumed {
			return nil, &billingWalletRefundBatchFailure{cause: billingRefundReviewError("receipt_invalid", "invalid paid wallet refund batch item"), splitSafe: true}
		}
		item.Recovery.AccountOrder = append([]string(nil), item.Recovery.AccountOrder...)
		encoded, err := common.Marshal(item.Recovery)
		if err != nil {
			return nil, err
		}
		if previous := plans[r.RequestID]; previous != nil {
			if !sameBillingIdentity(previous.item.Receipt, r) || previous.item.Actual != item.Actual || previous.recovery != string(encoded) {
				return nil, &billingWalletRefundBatchFailure{cause: billingRefundReviewError("identity_mismatch", "conflicting duplicate wallet refund batch item"), splitSafe: true}
			}
			continue
		}
		plans[r.RequestID] = &billingWalletRefundBatchPlan{item: item, recovery: string(encoded)}
		ids = append(ids, r.RequestID)
	}
	slices.Sort(ids)
	result := make(map[string]BillingWalletRefundSettlement, len(ids))
	for _, id := range ids {
		result[id] = BillingWalletRefundSettlement{}
	}
	timing := beginWalletLockTiming(DB, "wallet", "settlement_batch")
	db := billingWalletRefundBatchObservedDB(ctx, ids)
	commitAttempted := false
	reminder := walletQuotaWindow{policy: SnapshotWalletQuotaPolicy()}
	err := db.Transaction(func(tx *gorm.DB) error {
		timing.enterTransaction()
		defer timing.leaveTransaction()
		if _, err := billingAccountAdmissionNativeTx(tx); err != nil {
			return err
		}
		var owners []BillingFinalization
		if err := lockForUpdate(tx).Where("request_id IN ?", ids).Order(`request_id COLLATE "C"`).Find(&owners).Error; err != nil {
			return err
		}
		if len(owners) != len(ids) {
			return billingRefundReviewError("owner_missing", "wallet refund batch requires existing measured owners")
		}
		fresh := make([]*billingWalletRefundBatchPlan, 0, len(owners))
		freshIDs := make([]string, 0, len(owners))
		for _, owner := range owners {
			plan := plans[owner.RequestID]
			if plan == nil || !sameBillingIdentity(owner, plan.item.Receipt) {
				return billingRefundReviewError("identity_mismatch", "wallet refund batch owner identity mismatch")
			}
			if owner.ActualQuota != plan.item.Actual || owner.SettlementRecovery != plan.recovery {
				return billingRefundReviewError("recovery_mismatch", "wallet refund batch measured intent mismatch")
			}
			if owner.State == BillingSettled {
				continue
			}
			if owner.State != BillingSettlementReview {
				return ErrBillingFinalized
			}
			plan.owner = owner
			fresh = append(fresh, plan)
			freshIDs = append(freshIDs, owner.RequestID)
		}
		if len(fresh) == 0 {
			commitAttempted = true
			return nil
		}
		user, err := timing.lockFinancialUserRecord(tx, userID)
		if err != nil {
			return err
		}
		billingWalletRefundBatchObserver(ctx).recordWallet(fresh)
		if err := validateBillingWalletRefundBatchEvidenceTx(tx, userID, fresh); err != nil {
			return err
		}
		// Maintenance remains the original fixed wallet policy. Paid-only
		// refunds never restore bonus principal, but existing bonus provenance
		// and expiry must still be checked once under the same user lock.
		if err := normalizeLegacyQuotaTx(tx, user); err != nil {
			return err
		}
		if err := maintainMeasuredWalletRefundBonusTx(tx, user, fresh[0].entry); err != nil {
			return err
		}
		if err := applyBillingWalletRefundBatchTx(tx, user, fresh, result); err != nil {
			return err
		}
		if reminder.policy.notify != nil {
			var spent, closed int64
			for _, plan := range fresh {
				spent += int64(plan.item.Actual)
				closed += int64(plan.owner.SourceHeld)
			}
			if spent > 0 {
				reminder.prepare(user, int64(fresh[len(fresh)-1].row.TotalAfter), spent, closed)
			}
		}
		updated := reminder.updateOwners(tx.Where("request_id IN ? AND state = ?", freshIDs, BillingSettlementReview),
			&BillingFinalization{}, map[string]any{"state": BillingSettled, "next_retry_at": 0, "last_error_code": "", "last_error_class": "", "escalated_at": 0})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != int64(len(fresh)) {
			return errors.New("wallet refund batch terminal owner update count mismatch")
		}
		if os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") == "true" {
			now := common.GetTimestamp()
			events := make([]BillingProjectionEvent, 0, len(fresh))
			for _, plan := range fresh {
				e := BillingProjectionEvent{RequestID: plan.owner.RequestID, UserID: userID, TokenID: plan.owner.TokenID, Source: "wallet",
					ActualQuota: int64(plan.item.Actual), SettledAt: now, Version: 1, CreatedAt: now}
				e.PayloadHash = billingProjectionHash(e)
				events = append(events, e)
			}
			inserted := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&events)
			if inserted.Error != nil {
				return inserted.Error
			}
			if inserted.RowsAffected != int64(len(events)) {
				return errors.New("billing projection immutable event already exists")
			}
		}
		commitAttempted = true
		return nil
	})
	timing.finish(err)
	if err == nil {
		reminder.publish(nil)
		for id, item := range result {
			item.Applied = item.Ledger != nil
			result[id] = item
		}
		return result, nil
	}
	if !commitAttempted {
		return nil, &billingWalletRefundBatchFailure{cause: err, splitSafe: true}
	}
	// A failed COMMIT acknowledgement is never a rollback. Resolve the exact
	// immutable intent in a new transaction before allowing a bounded split.
	// Confirmed terminal results are replays, never fresh funding hydration.
	probeParent := ctx
	if ctx.Err() != nil {
		probeParent = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(probeParent, time.Second)
	defer cancel()
	allSettled, probeErr := reconcileBillingWalletRefundBatch(db.WithContext(probeCtx), ids, plans)
	if probeErr != nil {
		return nil, &billingWalletRefundBatchFailure{cause: errors.Join(err, probeErr)}
	}
	if !allSettled {
		return nil, &billingWalletRefundBatchFailure{cause: err, splitSafe: true}
	}
	for id := range result {
		result[id] = BillingWalletRefundSettlement{}
	}
	return result, nil
}

func reconcileBillingWalletRefundBatch(db *gorm.DB, ids []string, plans map[string]*billingWalletRefundBatchPlan) (bool, error) {
	allSettled := true
	err := db.Transaction(func(tx *gorm.DB) error {
		var owners []BillingFinalization
		if err := lockForUpdate(tx).Where("request_id IN ?", ids).Order(`request_id COLLATE "C"`).Find(&owners).Error; err != nil {
			return err
		}
		if len(owners) != len(ids) {
			return billingRefundReviewError("owner_missing", "wallet refund batch reconciliation owner missing")
		}
		for _, owner := range owners {
			plan := plans[owner.RequestID]
			if plan == nil || !sameBillingIdentity(owner, plan.item.Receipt) || owner.ActualQuota != plan.item.Actual || owner.SettlementRecovery != plan.recovery {
				return billingRefundReviewError("identity_mismatch", "wallet refund batch reconciliation identity mismatch")
			}
			switch owner.State {
			case BillingSettled:
			case BillingSettlementReview:
				allSettled = false
			default:
				return ErrBillingFinalized
			}
		}
		return nil
	})
	return allSettled && err == nil, err
}

func validateBillingWalletRefundBatchEvidenceTx(tx *gorm.DB, userID int, plans []*billingWalletRefundBatchPlan) error {
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(plans))
	keys := make(map[string]bool)
	for _, plan := range plans {
		ids = append(ids, plan.owner.RequestID)
		amount := plan.owner.PreConsumed - plan.item.Actual
		plan.entry = LedgerEntry{UserId: userID, Account: AccountPaid, Delta: amount, Reason: LedgerReasonBillingSettle,
			ReferenceType: "relay", ReferenceId: plan.owner.RequestID, RequestId: plan.owner.RequestID,
			IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:%d", plan.owner.RequestID, amount),
			CreditShares:   []LedgerShare{{Account: AccountPaid, Amount: amount}}}
		if err := validateCreditSharesEntry(plan.entry, plan.entry.CreditShares); err != nil {
			return err
		}
		keys[plan.entry.IdempotencyKey] = true
	}
	var rows []BalanceLedger
	if err := lockForUpdate(tx).Where("user_id = ? AND reference_type = ? AND reference_id IN ?", userID, "relay", ids).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	byRequest := make(map[string][]BalanceLedger, len(plans))
	for _, row := range rows {
		keys[row.IdempotencyKey] = true
		byRequest[row.ReferenceId] = append(byRequest[row.ReferenceId], row)
	}
	operationKeys := make([]string, 0, len(keys))
	for key := range keys {
		operationKeys = append(operationKeys, key)
	}
	var headers []BalanceLedgerOperation
	if err := lockForUpdate(tx).Where("idempotency_key IN ?", operationKeys).Order("id").Find(&headers).Error; err != nil {
		return err
	}
	operationIDs := make([]int, 0, len(headers))
	for _, header := range headers {
		operationIDs = append(operationIDs, header.Id)
	}
	var details []BalanceLedger
	if len(operationIDs) > 0 {
		// Do not filter these details by request or user: an alien detail on an
		// otherwise plausible original header must invalidate its proof.
		if err := lockForUpdate(tx).Where("operation_id IN ?", operationIDs).Order("operation_id, id").Find(&details).Error; err != nil {
			return err
		}
	}
	byOperation := make(map[int][]BalanceLedger, len(headers))
	for _, row := range details {
		byOperation[row.OperationId] = append(byOperation[row.OperationId], row)
	}
	snapshot := &billingWalletLedgerSnapshot{native: native, operations: make(map[string]billingWalletLedgerOperation, len(headers))}
	for i := range headers {
		header := &headers[i]
		snapshot.operations[header.IdempotencyKey] = billingWalletLedgerOperation{header: header, details: byOperation[header.Id]}
	}
	defer func() { snapshot.native, snapshot.operations = nil, nil }()
	for _, plan := range plans {
		if _, exists := snapshot.operations[plan.entry.IdempotencyKey]; exists {
			return errors.New("source settlement exists without atomic terminal owner")
		}
		original := byRequest[plan.owner.RequestID]
		if err := validateBillingWalletSourceRowsTx(tx, &plan.owner, original, snapshot); err != nil {
			return err
		}
		outstanding, err := walletRequestReceiptRowsTx(tx, userID, plan.owner.RequestID, original, snapshot)
		if err != nil {
			return err
		}
		if len(outstanding) != 1 || outstanding[0].Account != AccountPaid || outstanding[0].Amount != plan.owner.SourceHeld {
			return billingRefundReviewError("source_evidence", "paid wallet refund batch outstanding receipt changed")
		}
	}
	return nil
}

func applyBillingWalletRefundBatchTx(tx *gorm.DB, user *User, plans []*billingWalletRefundBatchPlan, result map[string]BillingWalletRefundSettlement) error {
	if err := validateBonusWallet(user); err != nil {
		return err
	}
	tokenDeltas := make(map[int]int)
	channelDeltas := make(map[int]int64)
	actualTotal := 0
	paid, total := user.QuotaPaid, user.Quota
	now := common.GetTimestamp()
	headers := make([]BalanceLedgerOperation, 0, len(plans))
	for _, plan := range plans {
		refund := plan.entry.Delta
		if refund > common.MaxWalletQuota-paid || refund > common.MaxWalletQuota-total ||
			plan.item.Actual > math.MaxInt-actualTotal || refund > math.MaxInt-tokenDeltas[plan.owner.TokenID] {
			return ErrWalletQuotaLimitExceeded
		}
		plan.header = BalanceLedgerOperation{IdempotencyKey: plan.entry.IdempotencyKey, UserId: user.Id,
			Operation: string(ledgerOpCredit), OperationSignature: ledgerOperationSignature(plan.entry, ledgerOpCredit),
			TotalBefore: total, TotalAfter: total + refund, CreatedAt: now}
		plan.row = BalanceLedger{UserId: user.Id, Account: string(AccountPaid), Delta: refund, BalanceBefore: paid, BalanceAfter: paid + refund,
			TotalBefore: total, TotalAfter: total + refund, Reason: plan.entry.Reason, ReferenceType: "relay", ReferenceId: plan.owner.RequestID,
			RequestId: plan.owner.RequestID, IdempotencyKey: plan.entry.IdempotencyKey, CreatedAt: now}
		paid, total = paid+refund, total+refund
		actualTotal += plan.item.Actual
		tokenDeltas[plan.owner.TokenID] += refund
		if channel := plan.item.Recovery.ChannelID; channel > 0 && plan.item.Actual > 0 {
			if int64(plan.item.Actual) > math.MaxInt64-channelDeltas[channel] {
				return errors.New("task channel accounting adjustment would overflow")
			}
			channelDeltas[channel] += int64(plan.item.Actual)
		}
		headers = append(headers, plan.header)
	}
	tokenIDs := make([]int, 0, len(tokenDeltas))
	for id := range tokenDeltas {
		tokenIDs = append(tokenIDs, id)
	}
	slices.Sort(tokenIDs)
	var tokens []Token
	if err := lockForUpdate(tx.Unscoped()).Where("id IN ?", tokenIDs).Order("id").Find(&tokens).Error; err != nil {
		return err
	}
	billingWalletRefundBatchObserver(tx.Statement.Context).recordTokens(tokens, plans)
	byToken := make(map[int]Token, len(tokens))
	for _, token := range tokens {
		RecordBillingRootLock(tx.Statement.Context, false)
		byToken[token.Id] = token
	}
	for _, plan := range plans {
		if token, exists := byToken[plan.owner.TokenID]; exists && (token.UserId != user.Id ||
			subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(plan.owner.TokenFingerprint)) != 1) {
			return billingRefundReviewError("identity_mismatch", "original billing token identity mismatch")
		}
	}
	// A batch can span midnight. Do not apply its aggregate refund
	// to a single day when different receipts own different reservations.
	for _, plan := range plans {
		if token, ok := byToken[plan.owner.TokenID]; ok {
			if err := applyDailyBillingDeltaTx(tx, token, plan.owner.CreatedAt, plan.entry.Delta); err != nil {
				return err
			}
		}
	}
	channelIDs := make([]int, 0, len(channelDeltas))
	for id := range channelDeltas {
		channelIDs = append(channelIDs, id)
	}
	slices.Sort(channelIDs)
	var channels []Channel
	if len(channelIDs) > 0 {
		if err := lockForUpdate(tx).Select("id", "used_quota").Where("id IN ?", channelIDs).Order("id").Find(&channels).Error; err != nil {
			return err
		}
	}
	// RETURNING includes the original immutable key. Map generated header IDs
	// by that key, never by the database's output order.
	inserted := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "idempotency_key"}}, DoNothing: true}, clause.Returning{}).Create(&headers)
	if inserted.Error != nil {
		return inserted.Error
	}
	if inserted.RowsAffected != int64(len(plans)) {
		return errors.New("source settlement exists without atomic terminal owner")
	}
	byKey := make(map[string]BalanceLedgerOperation, len(headers))
	for _, header := range headers {
		if _, duplicate := byKey[header.IdempotencyKey]; duplicate || header.Id <= 0 {
			return errors.New("wallet refund batch returned invalid operation identity")
		}
		byKey[header.IdempotencyKey] = header
	}
	rows := make([]BalanceLedger, 0, len(plans))
	for _, plan := range plans {
		header, exists := byKey[plan.header.IdempotencyKey]
		if !exists || header.UserId != user.Id || header.Operation != plan.header.Operation || header.OperationSignature != plan.header.OperationSignature ||
			header.TotalBefore != plan.header.TotalBefore || header.TotalAfter != plan.header.TotalAfter {
			return errors.New("wallet refund batch returned mismatched operation identity")
		}
		plan.row.OperationId = header.Id
		rows = append(rows, plan.row)
	}
	var updatedUser User
	updated := tx.Model(&updatedUser).Clauses(clause.Returning{Columns: []clause.Column{{Name: "id"}}}).
		Where("id = ? AND used_quota <= ? AND request_count <= ?", user.Id, math.MaxInt-actualTotal, math.MaxInt32-len(plans)).
		Updates(map[string]any{"quota_paid": paid, "quota": total, "used_quota": gorm.Expr("used_quota + ?", actualTotal), "request_count": gorm.Expr("request_count + ?", len(plans))})
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 || updatedUser.Id != user.Id {
		return errors.New("task user accounting adjustment would overflow or is invalid")
	}
	if err := tx.Clauses(clause.Returning{}).Create(&rows).Error; err != nil {
		return err
	}
	for _, token := range tokens {
		if err := applyLockedTokenQuotaDeltaTx(tx.Unscoped(), token, tokenDeltas[token.Id]); err != nil {
			return err
		}
	}
	for _, channel := range channels {
		delta := channelDeltas[channel.Id]
		var updatedChannel Channel
		updated := tx.Model(&updatedChannel).Clauses(clause.Returning{Columns: []clause.Column{{Name: "id"}}}).
			Where("id = ? AND used_quota <= ?", channel.Id, math.MaxInt64-delta).Update("used_quota", gorm.Expr("used_quota + ?", delta))
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 || updatedChannel.Id != channel.Id {
			return errors.New("task channel accounting adjustment would overflow or is invalid")
		}
	}
	rowPlans := make(map[string]*billingWalletRefundBatchPlan, len(plans))
	for _, plan := range plans {
		rowPlans[plan.entry.IdempotencyKey] = plan
	}
	seenRows := make(map[string]bool, len(rows))
	for _, row := range rows {
		plan := rowPlans[row.IdempotencyKey]
		returned := row
		returned.Id = 0
		if plan == nil || seenRows[row.IdempotencyKey] || row.Id <= 0 || returned != plan.row {
			return errors.New("wallet refund batch returned mismatched ledger identity")
		}
		seenRows[row.IdempotencyKey] = true
		result[row.RequestId] = BillingWalletRefundSettlement{Ledger: &LedgerResult{Rows: []BalanceLedger{row}, TotalBefore: row.TotalBefore,
			TotalAfter: row.TotalAfter, OperationID: row.OperationId}}
	}
	for _, plan := range plans {
		item := result[plan.owner.RequestID]
		if item.Ledger == nil {
			return errors.New("wallet refund batch returned mismatched ledger identity")
		}
		if plan.item.Actual > 0 {
			item.Outstanding = []LedgerShare{{Account: AccountPaid, Amount: plan.item.Actual}}
		}
		result[plan.owner.RequestID] = item
	}
	return nil
}
