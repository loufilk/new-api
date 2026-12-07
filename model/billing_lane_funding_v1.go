package model

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// There is NO runtime constructor. Only an explicit isolated fixture may create
// this private capability after the test hold ends. The independent DB schema
// also seals controls, grants and transfers. It is not a production feature flag.
type billingLaneV1LabCapability struct{ isolatedFixture bool }

var errBillingLaneV1Sealed = errors.New("paid lane funding is sealed")

var billingLaneV1SavepointSequence atomic.Uint64

// Explicitly check every savepoint operation. GORM Session(false) cannot clear
// DisableNestedTransaction inherited from the caller. Even with nested support
// enabled its Transaction helper does not propagate a failed RollbackTo. A
// failed cleanup therefore aborts the entire outer transaction: a caller cannot
// catch the primitive error and commit a partial escrow transfer.
func withBillingLaneV1Savepoint(tx *gorm.DB, apply func(*gorm.DB) error) (err error) {
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Error != nil || tx.DisableNestedTransaction {
		return errBillingLaneV1Sealed
	}
	name := fmt.Sprintf("billing_lane_v1_%d", billingLaneV1SavepointSequence.Add(1))
	fresh := tx.Session(&gorm.Session{NewDB: true})
	if err = fresh.Exec("SAVEPOINT " + name).Error; err != nil {
		return err
	}
	released := false
	defer func() {
		if released {
			return
		}
		// A cancelled business request must not prevent rollback. Cleanup is
		// bounded and never commits; failure makes the caller's tx unusable.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(tx.Statement.Context), time.Second)
		defer cancel()
		cleanup := tx.Session(&gorm.Session{NewDB: true, Context: ctx})
		cleanupErr := cleanup.Exec("ROLLBACK TO SAVEPOINT " + name).Error
		if cleanupErr == nil {
			cleanupErr = cleanup.Exec("RELEASE SAVEPOINT " + name).Error
		}
		if cleanupErr != nil {
			err = errors.Join(err, cleanupErr, tx.Rollback().Error)
		}
	}()
	if err = apply(fresh.Session(&gorm.Session{NewDB: true})); err != nil {
		return err
	}
	if err = fresh.Exec("RELEASE SAVEPOINT " + name).Error; err != nil {
		return err
	}
	released = true
	return nil
}

type billingLaneV1Transfer struct {
	TransferID            string               `gorm:"column:transfer_id;primaryKey"`
	Binding               billingLaneV1Binding `gorm:"embedded"`
	Amount                int
	InitialLeaseExpiresAt int64
	Signature             string
	PaidBefore            int
	PaidAfter             int
	KeyRemainingBefore    int
	KeyRemainingAfter     int
	KeyUsed               int
	LedgerOperationID     int
}

type billingLaneV1Control struct {
	LaneID           string `gorm:"column:lane_id;primaryKey"`
	UserID           int
	TokenID          int
	TokenFingerprint string
	LastEpoch        int64
	LastGeneration   int64
}

func billingLaneV1FundingSignature(b billingLaneV1Binding, transferID string, amount int, lease int64) (string, error) {
	if !b.valid() || !billingLaneV1ID.MatchString(transferID) || amount < 1 || amount > common.MaxQuota || lease <= 0 {
		return "", errBillingLaneV1Plan
	}
	data, err := common.Marshal(struct {
		Version    int
		Kind       string
		Binding    billingLaneV1Binding
		TransferID string
		Amount     int
		Lease      int64
	}{1, "paid_lane_allocation", b, transferID, amount, lease})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func billingLaneV1FundingEntry(b billingLaneV1Binding, transferID string, amount int) LedgerEntry {
	return LedgerEntry{UserId: b.UserID, Account: AccountPaid, Delta: amount, Reason: "lane_allocation_v1",
		ReferenceType: "lane_allocation", ReferenceId: transferID, IdempotencyKey: "lane:allocation:v1:" + transferID,
		DebitOrder: []LedgerAccount{AccountPaid}}
}

// Funding replay and return must verify the same complete original allocation,
// including the persisted grant link and both ledger totals. This predicate
// grants no new debit or credit authority.
func billingLaneV1FundingReceiptMatches(g billingLaneV1Grant, linkedFunding string, f billingLaneV1Transfer, op *BalanceLedgerOperation, rows []BalanceLedger) bool {
	if op == nil {
		return false
	}
	_, err := deriveOfflinePaidFundingWalletIdentityV2(billingLaneFundingIdentityV2Evidence{
		Grant: g, LinkedFundingID: linkedFunding, Funding: f, FundingOperation: *op, FundingRows: rows,
	})
	return err == nil
}

// fundPaidLaneGrantV1Tx prepares wallet, Key escrow, immutable transfer and grant
// atomically in the caller's transaction. Returned success is NOT COMMIT ACK.
// No request may be dispatched from this return. No used_quota is incremented.
// A forced savepoint rolls back the partial primitive even if a caller catches
// its error. The outer transaction still owns the final durability decision.
func fundPaidLaneGrantV1Tx(tx *gorm.DB, cap billingLaneV1LabCapability, b billingLaneV1Binding, transferID string, amount int, lease int64) (billingLaneV1Transfer, bool, error) {
	var receipt billingLaneV1Transfer
	if !cap.isolatedFixture {
		return receipt, false, errBillingLaneV1Sealed
	}
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun || tx.Error != nil || tx.DisableNestedTransaction || common.RedisEnabled {
		return receipt, false, errBillingLaneV1Sealed
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return receipt, false, errBillingLaneV1Sealed
	}
	signature, err := billingLaneV1FundingSignature(b, transferID, amount, lease)
	if err != nil {
		return receipt, false, err
	}
	var isolated bool
	// Lab guard is supplemental, not a user authorization check. No production
	// caller or grant migration exists. Fixtures must opt in on their own session.
	if err = tx.Raw("SELECT left(current_database(),20) = 'newapi_lane_fixture_' AND coalesce(current_setting('lane_v1.fixture_mode',true),'')='isolated'").Scan(&isolated).Error; err != nil {
		return receipt, false, err
	}
	if !isolated {
		return receipt, false, errBillingLaneV1Sealed
	}
	replayed := false
	err = withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		locked := func() *gorm.DB { return fresh().Clauses(clause.Locking{Strength: "UPDATE"}) }
		// Match every group-policy writer BEFORE user/Key/control locks. Use
		// the verified PG handle, not the global main-database dialect.
		if err := fresh().Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		var user User
		// Unscoped replay may recognize an old transfer after soft deletion. Fresh
		// funding below still rejects disabled/deleted identity and changed revisions.
		if err := locked().Unscoped().First(&user, b.UserID).Error; err != nil {
			return err
		}
		result := locked().Table("public.billing_lane_transfers_v1").Where("transfer_id=?", transferID).Take(&receipt)
		if result.Error == nil {
			if !receipt.Binding.same(b) || receipt.Signature != signature || receipt.Amount != amount || receipt.InitialLeaseExpiresAt != lease {
				return errBillingLaneV1Owner
			}
			grant, err := lockBillingLaneV1GrantTx(inner, b)
			if err != nil {
				return err
			}
			var linkedFunding string
			if err := fresh().Table("public.billing_lane_grants_v1").Select("funding_transfer_id").
				Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Scan(&linkedFunding).Error; err != nil {
				return err
			}
			op, rows, err := loadLedgerOperation(locked(), "lane:allocation:v1:"+transferID)
			if err != nil {
				return err
			}
			if !billingLaneV1FundingReceiptMatches(grant, linkedFunding, receipt, op, rows) {
				return errBillingLaneV1Owner
			}
			replayed = true
			return nil
		}
		if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return result.Error
		}
		if user.DeletedAt.Valid || user.Status != common.UserStatusEnabled || user.AuthVersion != b.UserAuthVersion || user.CacheRevision != b.UserRevision ||
			user.QuotaBonus != 0 || user.QuotaReward != 0 || user.QuotaPaid != user.Quota {
			return errBillingLaneV1Owner
		}
		var token Token
		if err := locked().First(&token, b.TokenID).Error; err != nil {
			return err
		}
		if token.UserId != b.UserID || token.CacheRevision != b.TokenRevision || subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(b.TokenFingerprint)) != 1 {
			return errBillingLaneV1Owner
		}
		var now int64
		if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		if lease <= now || token.ExpiredTime != -1 && lease > token.ExpiredTime {
			return errBillingLaneV1Plan
		}
		plan, err := planBillingLaneV1Allocation(billingLaneV1FundingSnapshot{Binding: b, UserEnabled: true,
			KeyEnabled: token.Status == common.TokenStatusEnabled, KeyUnlimited: token.UnlimitedQuota, KeyExpiresAt: token.ExpiredTime,
			PaidAvailable: user.QuotaPaid, KeyRemaining: token.RemainQuota, KeyUsed: token.UsedQuota}, transferID, amount, now)
		if err != nil {
			return err
		}
		control := billingLaneV1Control{LaneID: b.LaneID, UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint}
		if err = fresh().Table("public.billing_lane_controls_v1").Clauses(clause.OnConflict{DoNothing: true}).Create(&control).Error; err != nil {
			return err
		}
		if err = locked().Table("public.billing_lane_controls_v1").Where("lane_id=?", b.LaneID).Take(&control).Error; err != nil {
			return err
		}
		if control.UserID != b.UserID || control.TokenID != b.TokenID || control.TokenFingerprint != b.TokenFingerprint || control.LastEpoch == math.MaxInt64 || control.LastGeneration == math.MaxInt64 || b.Epoch != control.LastEpoch+1 || b.Generation != control.LastGeneration+1 {
			return errBillingLaneV1Owner
		}
		var live int64
		if err = fresh().Table("public.billing_lane_grants_v1").Where("lane_id=? AND phase<>'drained'", b.LaneID).Count(&live).Error; err != nil {
			return err
		}
		if live != 0 {
			return errBillingLaneV1Plan
		} // expiry is never a transfer/reclaim proof
		// SQL-only: never invalidate a global Redis or local cache before commit.
		// This sealed lab primitive refuses Redis-enabled processes above. A
		// future runtime adapter requires durable post-commit cache/version work.
		ledger, err := DebitQuotaTx(inner, billingLaneV1FundingEntry(b, transferID, amount), AccountPaid)
		if err != nil {
			return err
		}
		if ledger.Replayed || len(ledger.Rows) != 1 || ledger.Rows[0].Account != string(AccountPaid) || ledger.Rows[0].Delta != -amount || ledger.Rows[0].BalanceBefore != plan.PaidBefore || ledger.Rows[0].BalanceAfter != plan.PaidAfter {
			return errBillingLaneV1Owner
		}
		// Escrow transfer changes remaining capacity only. Consumption is recorded
		// later per common owner, never by allocation or by a broad ordinary helper.
		changed := fresh().Model(&Token{}).Where("id=? AND user_id=? AND cache_revision=? AND remain_quota=? AND used_quota=?", token.Id, b.UserID, b.TokenRevision, plan.KeyRemainingBefore, plan.KeyUsedBefore).Update("remain_quota", plan.KeyRemainingAfter)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Owner
		}
		grant := map[string]any{"lane_id": b.LaneID, "funding_epoch": b.Epoch, "holder_generation": b.Generation, "user_id": b.UserID, "token_id": b.TokenID, "token_fingerprint": b.TokenFingerprint,
			"token_revision": b.TokenRevision, "user_auth_version": b.UserAuthVersion, "user_revision": b.UserRevision, "lease_expires_at": lease,
			"paid_budget": amount, "key_budget": amount, "paid_available": amount, "key_available": amount, "held": 0, "spent": 0, "paid_returned": 0, "key_returned": 0, "open_requests": 0, "phase": "open", "funding_transfer_id": transferID}
		if err = fresh().Table("public.billing_lane_grants_v1").Create(grant).Error; err != nil {
			return err
		}
		receipt = billingLaneV1Transfer{TransferID: transferID, Binding: b, Amount: amount, InitialLeaseExpiresAt: lease, Signature: signature,
			PaidBefore: plan.PaidBefore, PaidAfter: plan.PaidAfter, KeyRemainingBefore: plan.KeyRemainingBefore, KeyRemainingAfter: plan.KeyRemainingAfter, KeyUsed: plan.KeyUsedBefore, LedgerOperationID: ledger.Rows[0].OperationId}
		if err = fresh().Table("public.billing_lane_transfers_v1").Create(&receipt).Error; err != nil {
			return err
		}
		changed = fresh().Table("public.billing_lane_controls_v1").Where("lane_id=? AND last_epoch=? AND last_generation=?", b.LaneID, control.LastEpoch, control.LastGeneration).
			Updates(map[string]any{"last_epoch": b.Epoch, "last_generation": b.Generation})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Owner
		}
		return nil
	})
	if err != nil {
		return billingLaneV1Transfer{}, false, err
	}
	return receipt, replayed, nil
}
