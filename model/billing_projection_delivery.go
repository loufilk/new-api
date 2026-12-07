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
	SinkID       string `gorm:"type:varchar(48);primaryKey;index:idx_projection_delivery_retry,priority:1"`
	RequestID    string `gorm:"type:varchar(64);primaryKey"`
	PayloadHash  string `gorm:"type:varchar(64);not null"`
	Generation   int64  `gorm:"not null"`
	LeaseUntil   int64  `gorm:"not null;index:idx_projection_delivery_due,priority:2;index:idx_projection_delivery_retry,priority:4"`
	DeliveredAt  int64  `gorm:"not null;default:0;index:idx_projection_delivery_due,priority:1;index:idx_projection_delivery_retry,priority:2"`
	FailureCode  string `gorm:"type:varchar(32);not null;default:''"`
	FailureCount int64  `gorm:"not null;default:0"`
	RetryAfter   int64  `gorm:"not null;default:0;index:idx_projection_delivery_retry,priority:3"`
}

// Failure metadata belongs to this analytical consumer only. It never changes
// source evidence, PG shadow cursors, or the financial owner.
const (
	ProjectionFailureInvalidSource       = "invalid_source"
	ProjectionFailurePayloadConflict     = "payload_conflict"
	ProjectionFailureGenerationExhausted = "generation_exhausted"
	ProjectionFailureWireRejected        = "wire_rejected"
	ProjectionFailureInsertUnconfirmed   = "insert_unconfirmed"
)

type BillingProjectionClaimBatch struct {
	Claims   []BillingProjectionClaim
	Deferred int
}

type BillingProjectionClaim struct {
	Event         BillingProjectionEvent
	Generation    int64
	PriorFailures int64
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
	batch, err := ClaimBillingProjectionDeliveryBatch(ctx, db, sink, destination, limit, lease)
	return batch.Claims, err
}

// ClaimBillingProjectionDeliveryBatch records a bounded retry delay for corrupt
// head events instead of rolling healthy claims back. Deferred is not delivered;
// all identities remain in the anti-join scan and require operator attention.
func ClaimBillingProjectionDeliveryBatch(ctx context.Context, db *gorm.DB, sink, destination string, limit int, lease time.Duration) (BillingProjectionClaimBatch, error) {
	if err := requireProjectionPostgres(db); err != nil {
		return BillingProjectionClaimBatch{}, err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) || limit < 1 || limit > 128 || lease < time.Second || lease > 5*time.Minute || lease%time.Second != 0 {
		return BillingProjectionClaimBatch{}, errors.New("invalid projection claim limits")
	}
	batch := BillingProjectionClaimBatch{Claims: make([]BillingProjectionClaim, 0, limit)}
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
   WHERE d.request_id IS NULL OR (d.delivered_at=0 AND d.lease_until<=? AND d.retry_after<=?)
   ORDER BY e.created_at,e.request_id LIMIT ?`, sink, now, now, limit).Scan(&events).Error; err != nil {
			return err
		}
		for _, e := range events {
			if !e.valid() {
				deferred, err := deferProjectionSourceTx(tx, sink, e, ProjectionFailureInvalidSource, now)
				if err != nil {
					return err
				}
				if deferred {
					batch.Deferred++
				}
				continue
			}
			var rows []BillingProjectionDelivery
			err := tx.Raw(`INSERT INTO billing_projection_deliveries AS current
    (sink_id,request_id,payload_hash,generation,lease_until,delivered_at)
    VALUES (?,?,?,1,?,0)
    ON CONFLICT(sink_id,request_id) DO UPDATE SET generation=current.generation+1,lease_until=EXCLUDED.lease_until,failure_code='',retry_after=0
    WHERE current.delivered_at=0 AND current.lease_until<=? AND current.retry_after<=? AND current.payload_hash=EXCLUDED.payload_hash AND current.generation<9223372036854775807
    RETURNING *`, sink, e.RequestID, e.PayloadHash, now+int64(lease/time.Second), now, now).Scan(&rows).Error
			if err != nil {
				return err
			}
			if len(rows) == 1 {
				batch.Claims = append(batch.Claims, BillingProjectionClaim{Event: e, Generation: rows[0].Generation, PriorFailures: rows[0].FailureCount})
				continue
			}
			var current BillingProjectionDelivery
			if err := tx.Where("sink_id=? AND request_id=?", sink, e.RequestID).First(&current).Error; err != nil {
				return err
			}
			code := ""
			if current.PayloadHash != e.PayloadHash {
				code = ProjectionFailurePayloadConflict
			} else if current.Generation == int64(9223372036854775807) {
				code = ProjectionFailureGenerationExhausted
			}
			if code != "" {
				deferred, err := deferProjectionSourceTx(tx, sink, e, code, now)
				if err != nil {
					return err
				}
				if deferred {
					batch.Deferred++
				}
			}
		}
		return nil
	})
	if err != nil {
		return BillingProjectionClaimBatch{}, err
	}
	return batch, nil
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
  AND d.failure_code='' AND d.retry_after=0
  AND d.lease_until>floor(extract(epoch FROM clock_timestamp()))::bigint
  AND EXISTS(SELECT 1 FROM billing_projection_sinks s WHERE s.sink_id=d.sink_id AND s.destination_hash=?)`, sink, c.Event.RequestID, c.Event.PayloadHash, c.Generation, destination)
	return result.RowsAffected == 1, result.Error
}

// A zero-generation record is not a dispatch capability. On conflict, preserve
// the ORIGINAL hash/generation/lease even when the source has been corrupted.
// A concurrent lease, ACK or newer retry deadline wins over this observation.
func deferProjectionSourceTx(tx *gorm.DB, sink string, e BillingProjectionEvent, code string, now int64) (bool, error) {
	if code != ProjectionFailureInvalidSource && code != ProjectionFailurePayloadConflict && code != ProjectionFailureGenerationExhausted {
		return false, errors.New("invalid analytical source failure code")
	}
	result := tx.Exec(`INSERT INTO billing_projection_deliveries AS current
 (sink_id,request_id,payload_hash,generation,lease_until,delivered_at,failure_code,failure_count,retry_after)
 VALUES (?,?,?,0,0,0,?,1,?)
 ON CONFLICT(sink_id,request_id) DO UPDATE SET failure_code=EXCLUDED.failure_code,
 failure_count=LEAST(GREATEST(current.failure_count,0),9223372036854775806)+1,retry_after=EXCLUDED.retry_after
 WHERE current.delivered_at=0 AND current.lease_until<=? AND current.retry_after<=?`,
		sink, e.RequestID, e.PayloadHash, code, now+60, now, now)
	return result.RowsAffected == 1, result.Error
}

// DeferBillingProjectionDelivery records a failed or UNKNOWN analytics insert,
// not a failed model invocation. No ACK, cursor advance, lease release, new
// generation, source rewrite or financial operation is performed. Repeated
// deferral of the same generation returns false without extending its deadline.
func DeferBillingProjectionDelivery(ctx context.Context, db *gorm.DB, sink, destination string, c BillingProjectionClaim, code string) (bool, error) {
	if err := requireProjectionPostgres(db); err != nil {
		return false, err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) || c.Generation <= 0 || !c.Event.valid() ||
		(code != ProjectionFailureWireRejected && code != ProjectionFailureInsertUnconfirmed) {
		return false, errors.New("invalid projection deferral")
	}
	result := db.WithContext(ctx).Exec(`UPDATE billing_projection_deliveries AS d
 SET failure_code=?,failure_count=LEAST(GREATEST(d.failure_count,0),9223372036854775806)+1,
 retry_after=GREATEST(d.lease_until,floor(extract(epoch FROM clock_timestamp()))::bigint+60)
 WHERE d.sink_id=? AND d.request_id=? AND d.payload_hash=? AND d.generation=? AND d.delivered_at=0
 AND d.failure_code='' AND d.retry_after=0
 AND EXISTS(SELECT 1 FROM billing_projection_sinks s WHERE s.sink_id=d.sink_id AND s.destination_hash=?)`,
		code, sink, c.Event.RequestID, c.Event.PayloadHash, c.Generation, destination)
	return result.RowsAffected == 1, result.Error
}

// InspectBillingProjectionDelivery is an explicit operator inspection, not a
// full-table scan added to the normal worker hot path. Results are a read-only,
// repeatable-read snapshot for an already bound sink, including deferred rows.
type BillingProjectionDeliveryStatus struct {
	Pending             int64 `json:"pending"`
	Acknowledged        int64 `json:"acknowledged"`
	Due                 int64 `json:"due"`
	Deferred            int64 `json:"deferred"`
	Leased              int64 `json:"leased"`
	FailedPending       int64 `json:"failed_pending"`
	OldestPendingAt     int64 `json:"oldest_pending_at"`
	OldestFailedAt      int64 `json:"oldest_failed_at"`
	InvalidSource       int64 `json:"invalid_source"`
	PayloadConflict     int64 `json:"payload_conflict"`
	GenerationExhausted int64 `json:"generation_exhausted"`
	WireRejected        int64 `json:"wire_rejected"`
	InsertUnconfirmed   int64 `json:"insert_unconfirmed"`
}

func InspectBillingProjectionDelivery(ctx context.Context, db *gorm.DB, sink, destination string) (BillingProjectionDeliveryStatus, error) {
	var status BillingProjectionDeliveryStatus
	if err := requireProjectionPostgres(db); err != nil {
		return status, err
	}
	if !projectionSinkName.MatchString(sink) || !projectionDigest.MatchString(destination) {
		return status, errors.New("invalid projection inspection")
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout = '5s'").Error; err != nil {
			return err
		}
		var bound BillingProjectionSink
		if err := tx.Where("sink_id=? AND destination_hash=?", sink, destination).First(&bound).Error; err != nil {
			return err
		}
		var now int64
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		return tx.Raw(`SELECT
  count(*) FILTER (WHERE COALESCE(d.delivered_at,0)=0) AS pending,
  count(*) FILTER (WHERE d.delivered_at>0) AS acknowledged,
  count(*) FILTER (WHERE COALESCE(d.delivered_at,0)=0 AND COALESCE(d.lease_until,0)<=? AND COALESCE(d.retry_after,0)<=?) AS due,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.retry_after>?) AS deferred,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.lease_until>?) AS leased,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_count>0) AS failed_pending,
  COALESCE(min(e.created_at) FILTER (WHERE COALESCE(d.delivered_at,0)=0),0) AS oldest_pending_at,
  COALESCE(min(e.created_at) FILTER (WHERE d.delivered_at=0 AND d.failure_count>0),0) AS oldest_failed_at,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_code='invalid_source') AS invalid_source,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_code='payload_conflict') AS payload_conflict,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_code='generation_exhausted') AS generation_exhausted,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_code='wire_rejected') AS wire_rejected,
  count(*) FILTER (WHERE d.delivered_at=0 AND d.failure_code='insert_unconfirmed') AS insert_unconfirmed
  FROM billing_projection_events e LEFT JOIN billing_projection_deliveries d ON d.sink_id=? AND d.request_id=e.request_id`, now, now, now, now, sink).Scan(&status).Error
	})
	if err != nil {
		return BillingProjectionDeliveryStatus{}, err
	}
	return status, nil
}
