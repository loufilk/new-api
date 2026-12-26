package model

import (
	"context"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TokenTransferQuote struct {
	TransferID    int64    `json:"transfer_id"`
	Version       int64    `json:"version"`
	Group         string   `json:"group"`
	Successor     string   `json:"successor,omitempty"`
	OriginalRatio float64  `json:"original_ratio"`
	TargetRatio   *float64 `json:"target_ratio"`
	Available     bool     `json:"available"`
}

type TokenTransferDecision struct {
	TransferID      int64    `json:"transfer_id"`
	ExpectedVersion int64    `json:"expected_version"`
	ExpectedRatio   *float64 `json:"expected_ratio"`
	Successor       string   `json:"successor"`
	Decision        string   `json:"decision"`
}

// ReviewTokenTransfer reads the owner's current personal price or applies
// an explicit decision. A missing or revoked target can still be declined
// without disclosing it. A normal status edit cannot do the confirmation.
func ReviewTokenTransfer(ctx context.Context, identity AuthSessionIdentity, tokenID int, decision *TokenTransferDecision) (TokenTransferQuote, error) {
	var quote TokenTransferQuote
	if tokenID <= 0 || identity.UserID <= 0 {
		return quote, ErrGroupRenamePermission
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return ErrGroupRenamePermission
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "group", "status").First(&user, identity.UserID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return ErrGroupRenamePermission
		}
		var token Token
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", tokenID, user.Id).First(&token).Error; err != nil {
			return err
		}
		if token.PendingTransferID <= 0 || token.Status != common.TokenStatusDisabled {
			return ErrTransferChanged
		}
		var record GroupKeyTransfer
		if err := lockForUpdate(tx).Where("id = ? AND token_id = ? AND user_id = ? AND state = ?", token.PendingTransferID, token.Id, user.Id, TransferPending).First(&record).Error; err != nil {
			return err
		}
		quote = TokenTransferQuote{TransferID: record.ID, Version: token.CacheRevision, Group: token.Group, OriginalRatio: record.OriginalRatio}
		if decision != nil && (decision.TransferID != record.ID || decision.ExpectedVersion != token.CacheRevision) {
			return ErrTransferChanged
		}
		fields := map[string]any{"pending_transfer_id": 0}
		audit := map[string]any{"decided_at": common.GetTimestamp(), "next_mail_at": 0}
		if record.MailStatus == "queued" || record.MailStatus == "sending" {
			audit["mail_status"] = "cancelled"
		}
		if decision != nil && decision.Decision == "decline" {
			fields["auto_transfer"] = false
			audit["state"] = TransferDeclined
		} else {
			policy, err := loadTransferPolicyTx(tx)
			if err != nil {
				return err
			}
			successors, err := readSuccessors(tx)
			if err != nil {
				return err
			}
			target := successors[token.Group]
			allowed, err := policy.eligible(tx, user, target)
			if err != nil {
				return err
			}
			if token.AutoTransfer && allowed && target != "" && target == record.Successor {
				quote.Available, err = successorAvailable(tx, target)
				if err != nil {
					return err
				}
				if quote.Available {
					_, ratio, err := policy.ratesForUser(tx, user, token.Group, target)
					if err != nil {
						return err
					}
					quote.Successor = target
					quote.TargetRatio = &ratio
				}
			}
			if decision == nil {
				return nil
			}
			if decision.Decision != "confirm" || !quote.Available || decision.Successor != target || decision.ExpectedRatio == nil || *decision.ExpectedRatio != *quote.TargetRatio {
				return ErrTransferChanged
			}
			if token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp() || !token.UnlimitedQuota && token.RemainQuota <= 0 {
				return ErrTokenInvalid
			}
			if err := requireBillingLaneV1TokenDrainedTx(tx, user.Id, token.Id); err != nil {
				return err
			}
			fields["group"] = target
			fields["status"] = common.TokenStatusEnabled
			audit["state"] = TransferConfirmed
			audit["confirmed_ratio"] = *quote.TargetRatio
		}
		if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
			return err
		}
		if err := tx.Model(&token).Updates(fields).Error; err != nil {
			return err
		}
		return tx.Model(&record).Updates(audit).Error
	})
	if err != nil {
		return TokenTransferQuote{}, err
	}
	return quote, nil
}
