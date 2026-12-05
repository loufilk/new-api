package model

import (
	"context"
	"errors"
	"regexp"
	"time"

	"gorm.io/gorm"
)

// Delivery is an optional analytical consumer. It never changes the financial
// owner or the existing PostgreSQL shadow projection's DeliveredAt cursor.
type BillingProjectionSink struct {
	SinkID          string `gorm:"type:varchar(48);primaryKey"`
	DestinationHash string `gorm:"type:varchar(64);not null"`
}

type BillingProjectionDelivery struct {
	SinkID      string `gorm:"type:varchar(48);primaryKey"`
	RequestID   string `gorm:"type:varchar(64);primaryKey"`
	PayloadHash string `gorm:"type:varchar(64);not null"`
	Generation  int64  `gorm:"not null"`
	LeaseUntil  int64  `gorm:"not null;index:idx_projection_delivery_due,priority:2"`
	DeliveredAt int64  `gorm:"not null;default:0;index:idx_projection_delivery_due,priority:1"`
}

type BillingProjectionClaim struct {
	Event      BillingProjectionEvent
	Generation int64
}

var projectionSinkName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
var projectionDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// MigrateBillingProjectionDelivery is deliberately absent from application
// startup/AutoMigrate. Operators must approve this additive migration separately.
func MigrateBillingProjectionDelivery(ctx context.Context, db *gorm.DB) error {
	if err := requireProjectionPostgres(db); err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout = '30s'").Error; err != nil {
			return err
		}
		return tx.AutoMigrate(&BillingProjectionSink{}, &BillingProjectionDelivery{})
	})
}

// BindBillingProjectionSink prevents reusing a cursor for another endpoint or
// source namespace. No automatic reset, deletion or historical backfill occurs.
func BindBillingProjectionSink(ctx context.Context, db *gorm.DB, sink, destination string) error {
	if err := requireProjectionPostgres(db); err != nil {
		return err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) {
		return errors.New("invalid projection sink identity")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO billing_projection_sinks(sink_id,destination_hash) VALUES (?,?) ON CONFLICT(sink_id) DO NOTHING`, sink, destination).Error; err != nil {
			return err
		}
		var saved BillingProjectionSink
		if err := tx.Where("sink_id = ?", sink).First(&saved).Error; err != nil {
			return err
		}
		if saved.DestinationHash != destination {
			return errors.New("projection sink destination changed; use a separately approved sink")
		}
		return nil
	})
}

// ClaimBillingProjectionDeliveries uses only SELECT on source events. Consumer
// locks live in its own delivery table. The lease limits dispatch authority, not
// financial reservations; expiry never changes a wallet or authorizes refund.
func ClaimBillingProjectionDeliveries(ctx context.Context, db *gorm.DB, sink, destination string, limit int, lease time.Duration) ([]BillingProjectionClaim, error) {
	if err := requireProjectionPostgres(db); err != nil {
		return nil, err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) || limit < 1 || limit > 128 || lease < time.Second || lease > 5*time.Minute || lease%time.Second != 0 {
		return nil, errors.New("invalid projection claim limits")
	}
	claims := make([]BillingProjectionClaim, 0, limit)
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout = '5s'").Error; err != nil {
			return err
		}
		var bound BillingProjectionSink
		if err := tx.Where("sink_id = ? AND destination_hash = ?", sink, destination).First(&bound).Error; err != nil {
			return err
		}
		var now int64
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		var events []BillingProjectionEvent
		if err := tx.Raw(`SELECT e.* FROM billing_projection_events e
   LEFT JOIN billing_projection_deliveries d ON d.sink_id=? AND d.request_id=e.request_id
   WHERE d.request_id IS NULL OR (d.delivered_at=0 AND d.lease_until<=?)
   ORDER BY e.created_at,e.request_id LIMIT ?`, sink, now, limit).Scan(&events).Error; err != nil {
			return err
		}
		for _, e := range events {
			if !e.valid() {
				return errors.New("invalid immutable source projection event")
			}
			var rows []BillingProjectionDelivery
			err := tx.Raw(`INSERT INTO billing_projection_deliveries AS current
    (sink_id,request_id,payload_hash,generation,lease_until,delivered_at)
    VALUES (?,?,?,1,?,0)
    ON CONFLICT(sink_id,request_id) DO UPDATE SET generation=current.generation+1,lease_until=EXCLUDED.lease_until
    WHERE current.delivered_at=0 AND current.lease_until<=? AND current.payload_hash=EXCLUDED.payload_hash AND current.generation<9223372036854775807
    RETURNING *`, sink, e.RequestID, e.PayloadHash, now+int64(lease/time.Second), now).Scan(&rows).Error
			if err != nil {
				return err
			}
			if len(rows) == 1 {
				claims = append(claims, BillingProjectionClaim{Event: e, Generation: rows[0].Generation})
				continue
			}
			var current BillingProjectionDelivery
			if err := tx.Where("sink_id=? AND request_id=?", sink, e.RequestID).First(&current).Error; err != nil {
				return err
			}
			if current.PayloadHash != e.PayloadHash || current.Generation == int64(9223372036854775807) {
				return errors.New("projection delivery immutable payload or generation conflict")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// AcknowledgeBillingProjectionDelivery is called only after a synchronous sink
// insert has been positively confirmed. Expired/stale generations cannot ACK.
// ACK loss may replay immutable analytics, never a model call or wallet debit.
func AcknowledgeBillingProjectionDelivery(ctx context.Context, db *gorm.DB, sink, destination string, c BillingProjectionClaim) (bool, error) {
	if err := requireProjectionPostgres(db); err != nil {
		return false, err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) || c.Generation <= 0 || !c.Event.valid() {
		return false, errors.New("invalid projection acknowledgement")
	}
	result := db.WithContext(ctx).Exec(`UPDATE billing_projection_deliveries AS d
  SET delivered_at=floor(extract(epoch FROM clock_timestamp()))::bigint
  WHERE d.sink_id=? AND d.request_id=? AND d.payload_hash=? AND d.generation=? AND d.delivered_at=0
  AND d.lease_until>floor(extract(epoch FROM clock_timestamp()))::bigint
  AND EXISTS(SELECT 1 FROM billing_projection_sinks s WHERE s.sink_id=d.sink_id AND s.destination_hash=?)`, sink, c.Event.RequestID, c.Event.PayloadHash, c.Generation, destination)
	return result.RowsAffected == 1, result.Error
}
