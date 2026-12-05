package model

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"gorm.io/gorm"
)

// BillingProjectionDeliveryTotals is about a single bound analytical sink,
// not the PG-local shadow projection cursor or a ClickHouse readback.
type BillingProjectionDeliveryTotals struct {
	SourceEvents                  int64  `json:"source_events"`
	NeverClaimed                  int64  `json:"never_claimed"`
	ActiveLease                   int64  `json:"active_lease"`
	ExpiredLease                  int64  `json:"expired_lease"`
	Acknowledged                  int64  `json:"acknowledged"`
	InvalidCursorState            int64  `json:"invalid_cursor_state"`
	UnacknowledgedCursorAnomalies int64  `json:"unacknowledged_cursor_anomalies"`
	OldestVisibleSourceCreatedAt  *int64 `json:"oldest_visible_source_created_at"`
	OldestUnacknowledgedCreatedAt *int64 `json:"oldest_unacknowledged_created_at"`
}

// All fields are aggregate metadata and fixed classifications. No source ID,
// user/Key ID, hash, DSN, namespace or other raw evidence is returned.
type BillingProjectionDeliveryStatus struct {
	BillingProjectionDeliveryTotals
	ObservedAtUnix                 int64  `json:"observed_at_unix"`
	OldestUnacknowledgedAgeSeconds *int64 `json:"oldest_unacknowledged_age_seconds"`
	EligibleSampleLimit            int    `json:"eligible_sample_limit"`
	EligibleSampleExamined         int    `json:"eligible_sample_examined"`
	EligibleSampleIssues           int    `json:"eligible_sample_issues"`
	FirstSampleIssuePosition       int    `json:"first_sample_issue_position,omitempty"`
	FirstSampleIssue               string `json:"first_sample_issue,omitempty"`
}

type projectionDeliveryStatusCandidate struct {
	BillingProjectionEvent `gorm:"embedded"`
	HasDelivery            bool
	DeliveryPayloadHash    string
	DeliveryGeneration     int64
}

func (c projectionDeliveryStatusCandidate) issue() string {
	e := c.BillingProjectionEvent
	if !e.valid() {
		return "invalid_source_event"
	}
	if c.HasDelivery {
		if c.DeliveryPayloadHash != e.PayloadHash {
			return "cursor_payload_conflict"
		}
		if c.DeliveryGeneration == 1<<63-1 {
			return "cursor_generation_exhausted"
		}
		if c.DeliveryGeneration <= 0 {
			return "invalid_cursor_generation"
		}
	}
	// Reuse the exporter's exact field validation with a fixed valid internal
	// namespace. This is NOT a destination check and never opens an HTTP sink.
	wire := billingprojection.Event{Namespace: "status_probe", RequestID: e.RequestID, UserID: e.UserID,
		Source: e.Source, ActualQuota: e.ActualQuota, SettledAt: e.SettledAt, Version: e.Version}
	if wire.Seal() != nil {
		return "invalid_wire_event"
	}
	return ""
}

// InspectBillingProjectionDelivery observes a previously bound sink. It does
// not bind, claim, renew, ACK, repair or call a network sink. A repeatable-read
// PG snapshot keeps counts/sample coherent; rows are committed and visible to
// that snapshot, but source CreatedAt is NOT the PG commit timestamp. A failed
// or timed-out inspection returns no status rather than a false healthy zero.
func InspectBillingProjectionDelivery(ctx context.Context, db *gorm.DB, sink string, sampleLimit int) (BillingProjectionDeliveryStatus, error) {
	if ctx == nil || db == nil || db.Config == nil || db.Statement == nil || db.Dialector == nil || db.Statement.ConnPool == nil ||
		db.Dialector.Name() != "postgres" || db.DryRun || db.Error != nil || !projectionSinkName.MatchString(sink) || sampleLimit < 1 || sampleLimit > 128 {
		return BillingProjectionDeliveryStatus{}, errors.New("invalid analytical status parameters")
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return BillingProjectionDeliveryStatus{}, errors.New("analytical status requires an independent read-only transaction")
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status := BillingProjectionDeliveryStatus{EligibleSampleLimit: sampleLimit}
	err := db.Session(&gorm.Session{NewDB: true, Context: bounded}).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout='250ms'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout='2s'").Error; err != nil {
			return err
		}
		var binding struct{ DestinationHash string }
		if err := tx.Table("billing_projection_sinks").Select("destination_hash").Where("sink_id=?", sink).Take(&binding).Error; err != nil {
			return err // missing/unreadable sink is not an empty queue
		}
		if !projectionDigest.MatchString(binding.DestinationHash) {
			return errors.New("invalid analytical sink binding")
		}
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&status.ObservedAtUnix).Error; err != nil {
			return err
		}
		if status.ObservedAtUnix <= 0 {
			return errors.New("invalid analytical status clock")
		}
		const joined = ` FROM billing_projection_events e LEFT JOIN billing_projection_deliveries d ON d.sink_id=? AND d.request_id=e.request_id`
		if err := tx.Raw(`SELECT count(*) AS source_events,
		 count(*) FILTER(WHERE d.request_id IS NULL) AS never_claimed,
		 count(*) FILTER(WHERE d.delivered_at=0 AND d.lease_until>?) AS active_lease,
		 count(*) FILTER(WHERE d.delivered_at=0 AND d.lease_until<=?) AS expired_lease,
		 count(*) FILTER(WHERE d.delivered_at>0) AS acknowledged,
		 count(*) FILTER(WHERE d.request_id IS NOT NULL AND
		  (d.delivered_at IS NULL OR d.delivered_at<0 OR (d.delivered_at=0 AND d.lease_until IS NULL))) AS invalid_cursor_state,
		 count(*) FILTER(WHERE d.request_id IS NOT NULL AND coalesce(d.delivered_at,0)<=0 AND (
		  d.payload_hash IS DISTINCT FROM e.payload_hash OR d.generation IS NULL OR d.generation<=0 OR d.generation=9223372036854775807
		 )) AS unacknowledged_cursor_anomalies,
		 min(e.created_at) AS oldest_visible_source_created_at,
		 min(e.created_at) FILTER(WHERE coalesce(d.delivered_at,0)<=0) AS oldest_unacknowledged_created_at`+joined,
			status.ObservedAtUnix, status.ObservedAtUnix, sink).Scan(&status.BillingProjectionDeliveryTotals).Error; err != nil {
			return err
		}
		var candidates []projectionDeliveryStatusCandidate
		if err := tx.Raw(`SELECT e.request_id,e.user_id,e.token_id,e.source,e.actual_quota,e.settled_at,e.version,e.payload_hash,
		 d.request_id IS NOT NULL AS has_delivery,coalesce(d.payload_hash,'') AS delivery_payload_hash,
		 coalesce(d.generation,0) AS delivery_generation`+joined+`
		 WHERE d.request_id IS NULL OR (d.delivered_at=0 AND d.lease_until<=?)
		 ORDER BY e.created_at,e.request_id LIMIT ?`, sink, status.ObservedAtUnix, sampleLimit).Scan(&candidates).Error; err != nil {
			return err
		}
		status.EligibleSampleExamined = len(candidates)
		for i, candidate := range candidates {
			if issue := candidate.issue(); issue != "" {
				status.EligibleSampleIssues++
				if status.FirstSampleIssue == "" {
					status.FirstSampleIssue = issue
					status.FirstSampleIssuePosition = i + 1
				}
			}
		}
		if at := status.OldestUnacknowledgedCreatedAt; at != nil && *at > 0 && *at <= status.ObservedAtUnix {
			age := status.ObservedAtUnix - *at
			status.OldestUnacknowledgedAgeSeconds = &age
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return BillingProjectionDeliveryStatus{}, err
	}
	if err := bounded.Err(); err != nil {
		return BillingProjectionDeliveryStatus{}, err
	}
	return status, nil
}
