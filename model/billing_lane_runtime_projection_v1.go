package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A live lane settlement always emits the shared analytical outbox in the
// financial transaction. The reporting event cannot authorize settlement; its
// unique key and exact original fields make retries and cross-store export safe.
// The independent sealed fixture keeps its original statistics-only contract.
func enqueueFundedLaneV1ProjectionTx(tx *gorm.DB, owner billingLaneV1Owner, replayed bool) error {
	if owner.Source != billingLaneV1Source || owner.State != "lane_settled_v1" || owner.ActualQuota < 1 || owner.ActualQuota > common.MaxQuota {
		return errBillingLaneV1Owner
	}
	if replayed {
		var event BillingProjectionEvent
		if err := tx.Session(&gorm.Session{NewDB: true}).Where("request_id=?", owner.RequestID).Take(&event).Error; err != nil {
			return err
		}
		if !event.valid() || event.UserID != owner.UserID || event.TokenID != owner.TokenID || event.Source != billingLaneV1Source || event.ActualQuota != int64(owner.ActualQuota) {
			return errBillingLaneV1Owner
		}
		return nil
	}
	now := time.Now().Unix()
	e := BillingProjectionEvent{RequestID: owner.RequestID, UserID: owner.UserID, TokenID: owner.TokenID, Source: billingLaneV1Source, ActualQuota: int64(owner.ActualQuota), SettledAt: now, Version: 1, CreatedAt: now}
	e.PayloadHash = billingProjectionHash(e)
	result := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&e)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errBillingLaneV1Owner
	}
	if err := tx.Session(&gorm.Session{NewDB: true}).Exec("INSERT INTO public.billing_lane_projection_pending_v1(request_id) VALUES(?)", owner.RequestID).Error; err != nil {
		return err
	}
	return enqueueFundedLaneLogTx(tx, owner.BillingFinalization)
}
