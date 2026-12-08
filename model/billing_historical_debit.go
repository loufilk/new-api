package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// HistoricalDebitApproval records a separately approved manual charge, never
// measured model usage. Debt permission applies only to this exact account and
// amount; it is not a global wallet setting.
type HistoricalDebitApproval struct {
	UserID            int    `json:"user_id"`
	Username          string `json:"username"`
	Quota             int    `json:"quota"`
	AllowNegativePaid bool   `json:"allow_negative_paid"`
}
type HistoricalDebitManifest struct {
	CaseID       string                    `json:"case_id"`
	OperatorID   int                       `json:"operator_id"`
	Currency     string                    `json:"currency"`
	QuotaPerUnit int                       `json:"quota_per_unit"`
	Meaning      string                    `json:"meaning"`
	Approvals    []HistoricalDebitApproval `json:"approvals"`
}
type HistoricalDebitResult struct {
	UserID      int    `json:"user_id"`
	Username    string `json:"username"`
	Quota       int    `json:"quota"`
	Before      int    `json:"before"`
	After       int    `json:"after"`
	OperationID int    `json:"operation_id"`
	Replayed    bool   `json:"replayed"`
}

func normalizeHistoricalDebitManifest(m HistoricalDebitManifest) (HistoricalDebitManifest, string, error) {
	if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$").MatchString(m.CaseID) ||
		m.OperatorID <= 0 || m.Currency != "USD" || m.QuotaPerUnit != 500000 ||
		m.Meaning != "additional_manual_debit" || len(m.Approvals) == 0 || len(m.Approvals) > 1000 {
		return m, "", ErrLedgerInvalidEntry
	}
	m.Approvals = slices.Clone(m.Approvals)
	slices.SortFunc(m.Approvals, func(a, b HistoricalDebitApproval) int {
		if a.UserID < b.UserID {
			return -1
		}
		if a.UserID > b.UserID {
			return 1
		}
		return 0
	})
	total := 0
	for i, a := range m.Approvals {
		if a.UserID <= 0 || a.Username == "" || a.Quota <= 0 || a.Quota > common.MaxWalletQuota-total ||
			(i > 0 && m.Approvals[i-1].UserID == a.UserID) {
			return m, "", ErrLedgerInvalidEntry
		}
		total += a.Quota
	}
	body, err := common.Marshal(m)
	return m, string(body), err
}

// ApplyApprovedHistoricalDebits is a trusted maintenance operation, not an HTTP
// authentication shortcut. The caller must be an authorized database operator.
// The persisted active root identity and immutable complete manifest are checked
// in the same transaction as all ledger rows and the operation audit.
func ApplyApprovedHistoricalDebits(ctx context.Context, db *gorm.DB, m HistoricalDebitManifest) ([]HistoricalDebitResult, error) {
	m, body, err := normalizeHistoricalDebitManifest(m)
	if err != nil {
		return nil, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	eventID := fmt.Sprintf("%x", sha256.Sum256([]byte("historical-debit:"+m.CaseID)))
	var results []HistoricalDebitResult
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := lockForUpdate(tx).First(&actor, m.OperatorID).Error; err != nil {
			return err
		}
		if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled {
			return ErrUserQuotaPermission
		}
		var prior AuditLog
		err := tx.Where("event_id = ?", eventID).First(&prior).Error
		replay := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if replay && (prior.Content != body || prior.Action != "billing.historical_manual_debit" || !prior.Success) {
			return ErrLedgerIdempotencyConflict
		}
		for _, a := range m.Approvals {
			var user User
			if err := lockForUpdate(tx).First(&user, a.UserID).Error; err != nil {
				return err
			}
			if user.Username != a.Username {
				return fmt.Errorf("%w: account identity changed for %d", ErrLedgerInvalidEntry, a.UserID)
			}
			entry := LedgerEntry{UserId: a.UserID, Account: AccountPaid, Delta: a.Quota,
				Reason: LedgerReasonAdminSubtract, ReferenceType: "historical_manual_debit",
				ReferenceId: digest, RequestId: eventID, OperatorId: m.OperatorID, Metadata: body,
				IdempotencyKey: fmt.Sprintf("historical_manual_debit:%s:%d", m.CaseID, a.UserID),
				DebitOrder:     []LedgerAccount{AccountPaid}, approvedHistoricalPaidDebt: a.AllowNegativePaid}
			result, err := applyLedgerToLockedUserTx(tx, &user, entry, entry.IdempotencyKey, ledgerOpDebit,
				func(_ *gorm.DB, u *User) ([]accountDelta, error) {
					if a.AllowNegativePaid {
						if u.QuotaPaid < -common.MaxWalletQuota+a.Quota {
							return nil, ErrWalletQuotaLimitExceeded
						}
						return []accountDelta{{account: AccountPaid, delta: -a.Quota}}, nil
					}
					return planDebit(u, a.Quota, []LedgerAccount{AccountPaid})
				})
			if err != nil {
				return fmt.Errorf("user %d: %w", a.UserID, err)
			}
			if result.Replayed != replay {
				return fmt.Errorf("%w: incomplete historical debit batch", ErrLedgerIdempotencyConflict)
			}
			results = append(results, HistoricalDebitResult{a.UserID, a.Username, a.Quota, result.TotalBefore, result.TotalAfter, result.OperationID, result.Replayed})
		}
		if replay {
			return nil
		}
		return tx.Create(&AuditLog{EventId: eventID, UserId: actor.Id, Username: actor.Username, ActorRole: actor.Role,
			CreatedAt: common.GetTimestamp(), Category: AuditCategoryOperation, Action: "billing.historical_manual_debit",
			AuthMethod: "maintenance", Method: "CLI", Route: "billing-historical-debit", Status: 200, Success: true,
			RequestId: eventID, Content: body, Other: AuditOther{Op: &AuditOperation{Action: "billing.historical_manual_debit",
				Params: AuditFields{"case_id": m.CaseID, "manifest_sha256": digest, "kind": "additional_manual_debit", "currency": "USD", "quota_per_unit": 500000}},
				AdminInfo: &AuditAdminInfo{AdminID: actor.Id, AdminUsername: actor.Username, AdminRole: actor.Role, AuthMethod: "maintenance"}}}).Error
	})
	if err != nil {
		return nil, err
	}
	for _, a := range m.Approvals {
		RefreshUserQuotaCache(a.UserID, 0)
	}
	return results, nil
}
