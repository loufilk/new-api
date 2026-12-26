package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// ClaimGroupTransferMail takes a short, renewable-by-retry lease. The actual
// delivery happens outside the transaction. Re-read the current owner on
// every claim instead of storing their address in the audit.
func ClaimGroupTransferMail(ctx context.Context, now int64) (*GroupKeyTransfer, *User, error) {
	var row GroupKeyTransfer
	var user User
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := lockForUpdate(tx).Where("state = ? AND mail_status IN ? AND next_mail_at <= ?", TransferPending, []string{"queued", "sending"}, now).Order("next_mail_at,id").Limit(1).Find(&row)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		var live int64
		if err := tx.Model(&Token{}).Where("id = ? AND user_id = ? AND pending_transfer_id = ? AND status = ?", row.TokenID, row.UserID, row.ID, common.TokenStatusDisabled).Count(&live).Error; err != nil {
			return err
		}
		if live > 0 {
			if err := tx.Select("id", "email", "setting", "email_verified_address", "email_verification_version", "email_verified_at").Where("id = ? AND status = ?", row.UserID, common.UserStatusEnabled).Limit(1).Find(&user).Error; err != nil {
				return err
			}
		}
		row.MailAttempts++
		row.MailStatus = "sending"
		row.NextMailAt = now + 120
		if live == 0 || user.Id == 0 {
			row.MailStatus = "cancelled"
			row.NextMailAt = 0
		} else if user.Email == "" {
			row.MailStatus = "missing_email"
			row.NextMailAt = 0
		} else if !VerifiedSupportEmail(&user) {
			row.MailStatus = "unverified_email"
			row.NextMailAt = 0
		}
		return tx.Model(&row).Select("mail_status", "mail_attempts", "next_mail_at").Updates(&row).Error
	})
	if err != nil || row.ID == 0 {
		return nil, nil, err
	}
	if row.MailStatus != "sending" {
		return &row, nil, nil
	}
	return &row, &user, nil
}

func FinishGroupTransferMail(ctx context.Context, row *GroupKeyTransfer, now int64, delivered bool) error {
	if row == nil || row.ID <= 0 || row.MailAttempts < 1 {
		return errors.New("invalid group transfer email claim")
	}
	state, next := "sent", int64(0)
	if !delivered {
		state = "failed"
		if row.MailAttempts < 8 {
			state = "queued"
			next = now + (60 << (row.MailAttempts - 1))
		}
	}
	return DB.WithContext(ctx).Model(&GroupKeyTransfer{}).Where("id = ? AND state = ? AND mail_status = ? AND mail_attempts = ?", row.ID, TransferPending, "sending", row.MailAttempts).Updates(map[string]any{"mail_status": state, "next_mail_at": next}).Error
}
