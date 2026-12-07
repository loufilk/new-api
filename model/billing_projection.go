package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BillingProjectionEvent is shadow reporting evidence, not financial authority.
// Never remove the original request key as part of time-based bucket retention.
type BillingProjectionEvent struct {
	RequestID   string `gorm:"type:varchar(64);primaryKey;index:idx_billing_projection_pending,priority:3"`
	UserID      int    `gorm:"not null"`
	TokenID     int    `gorm:"not null"`
	Source      string `gorm:"type:varchar(16);not null"`
	ActualQuota int64  `gorm:"not null"`
	SettledAt   int64  `gorm:"not null"`
	Version     int    `gorm:"not null"`
	PayloadHash string `gorm:"type:varchar(64);not null"`
	DeliveredAt int64  `gorm:"not null;default:0;index:idx_billing_projection_pending,priority:1"`
	CreatedAt   int64  `gorm:"not null;index:idx_billing_projection_pending,priority:2"`
}

// BillingProjectionApplied is a global projection guard, independent of time
// buckets and delivery acknowledgements. Preserve it across archival/replay.
type BillingProjectionApplied struct {
	RequestID   string `gorm:"type:varchar(64);primaryKey"`
	PayloadHash string `gorm:"type:varchar(64);not null"`
}

func (BillingProjectionApplied) TableName() string { return "billing_projection_applied" }

type BillingProjectionBucket struct {
	BucketStart  int64  `gorm:"primaryKey;autoIncrement:false"`
	UserID       int    `gorm:"primaryKey;autoIncrement:false"`
	TokenID      int    `gorm:"primaryKey;autoIncrement:false"`
	Source       string `gorm:"type:varchar(16);primaryKey"`
	RequestCount int64  `gorm:"not null"`
	TotalQuota   int64  `gorm:"not null"`
}

func requireProjectionPostgres(db *gorm.DB) error {
	if db == nil || db.Dialector.Name() != "postgres" {
		return errors.New("billing shadow projection requires PostgreSQL")
	}
	return nil
}

func billingProjectionHash(e BillingProjectionEvent) string {
	// Fixed primitives: the array framing is unambiguous and cannot include
	// credentials, raw request bodies or floating-point estimates.
	raw, _ := common.Marshal([]any{e.Version, e.RequestID, e.UserID, e.TokenID, e.Source, e.ActualQuota, e.SettledAt})
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func enqueueBillingProjectionTx(tx *gorm.DB, owner *BillingFinalization, actual int) error {
	if os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") != "true" {
		return nil
	}
	if err := requireProjectionPostgres(tx); err != nil {
		return err
	}
	if owner.State != BillingSettled || actual < 0 || actual > common.MaxQuota {
		return errors.New("invalid billing projection owner")
	}
	now := time.Now().Unix()
	e := BillingProjectionEvent{RequestID: owner.RequestID, UserID: owner.UserID, TokenID: owner.TokenID, Source: owner.Source,
		ActualQuota: int64(actual), SettledAt: now, Version: 1, CreatedAt: now}
	e.PayloadHash = billingProjectionHash(e)
	out := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&e)
	if out.Error != nil {
		return out.Error
	}
	if out.RowsAffected != 1 {
		// The genuine settled replay returns before this hook. Identical event
		// content cannot authorize a new apply after accidental owner removal.
		return errors.New("billing projection immutable event already exists")
	}
	return nil
}

// MigrateBillingProjection is an explicit additive maintenance action. Startup
// and old instances never migrate these tables automatically or backfill them.
func MigrateBillingProjection(ctx context.Context, db *gorm.DB) error {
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
		return tx.AutoMigrate(&BillingProjectionEvent{}, &BillingProjectionApplied{}, &BillingProjectionBucket{})
	})
}

type BillingProjectionStatus struct {
	Pending                 int64 `json:"pending"`
	Delivered               int64 `json:"delivered"`
	OldestPendingAt         int64 `json:"oldest_pending_at"`
	OldestPendingAgeSeconds int64 `json:"oldest_pending_age_seconds"`
}

func InspectBillingProjection(ctx context.Context, db *gorm.DB) (BillingProjectionStatus, error) {
	var status BillingProjectionStatus
	if err := requireProjectionPostgres(db); err != nil {
		return status, err
	}
	err := db.WithContext(ctx).Model(&BillingProjectionEvent{}).Select(
		"count(*) FILTER (WHERE delivered_at = 0) AS pending, count(*) FILTER (WHERE delivered_at > 0) AS delivered, COALESCE(min(created_at) FILTER (WHERE delivered_at = 0), 0) AS oldest_pending_at",
	).Scan(&status).Error
	if status.OldestPendingAt > 0 {
		status.OldestPendingAgeSeconds = max(int64(0), time.Now().Unix()-status.OldestPendingAt)
	}
	return status, err
}

func (e BillingProjectionEvent) valid() bool {
	return e.RequestID != "" && e.Version == 1 && e.UserID > 0 && e.TokenID >= 0 && e.SettledAt > 0 &&
		e.ActualQuota >= 0 && e.ActualQuota <= int64(common.MaxQuota) &&
		(e.Source == "wallet" || e.Source == "subscription" || e.Source == billingLaneV1Source) && e.PayloadHash == billingProjectionHash(e)
}

// ProjectBillingBatch commits guard, statistics and ack together. It never
// spends money or calls a network sink; a failed batch preserves its events.
func ProjectBillingBatch(ctx context.Context, db *gorm.DB, limit int) (int, error) {
	if err := requireProjectionPostgres(db); err != nil {
		return 0, err
	}
	if limit < 1 || limit > 128 {
		return 0, errors.New("projection batch must be between 1 and 128")
	}
	processed := 0
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout = '10s'").Error; err != nil {
			return err
		}
		var events []BillingProjectionEvent
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("delivered_at = 0").Order("created_at, request_id").Limit(limit).Find(&events).Error
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		for _, e := range events {
			if !e.valid() {
				return errors.New("invalid billing projection event")
			}
		}
		fresh, err := claimBillingProjectionGuards(tx, events)
		if err != nil {
			return err
		}
		grouped := make(map[string]*BillingProjectionBucket, len(events))
		ids := make([]string, 0, len(events))
		for _, e := range events {
			if fresh[e.RequestID] {
				// Epoch flooring to 15-minute UTC intervals: never rebucket
				// a replay according to observer timezone or delivery month.
				at := e.SettledAt / 900 * 900
				key := strconv.FormatInt(at, 10) + ":" + strconv.Itoa(e.UserID) + ":" + strconv.Itoa(e.TokenID) + ":" + e.Source
				if grouped[key] == nil {
					grouped[key] = &BillingProjectionBucket{BucketStart: at, UserID: e.UserID, TokenID: e.TokenID, Source: e.Source}
				}
				grouped[key].RequestCount++
				grouped[key].TotalQuota += e.ActualQuota // <= 128 * MaxQuota; bounded int64 addition.
			}
			ids = append(ids, e.RequestID)
		}
		keys := make([]string, 0, len(grouped))
		for key := range grouped {
			keys = append(keys, key)
		}
		sort.Strings(keys) // stable bucket lock order across workers
		for _, key := range keys {
			b := grouped[key]
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "bucket_start"}, {Name: "user_id"}, {Name: "token_id"}, {Name: "source"}},
				DoUpdates: clause.Assignments(map[string]any{
					"request_count": gorm.Expr("billing_projection_buckets.request_count + ?", b.RequestCount),
					"total_quota":   gorm.Expr("billing_projection_buckets.total_quota + ?", b.TotalQuota),
				}),
			}).Create(b).Error; err != nil {
				return err
			}
		}
		out := tx.Model(&BillingProjectionEvent{}).Where("request_id IN ? AND delivered_at = 0", ids).Update("delivered_at", time.Now().Unix())
		if out.Error != nil {
			return out.Error
		}
		if out.RowsAffected != int64(len(ids)) {
			return errors.New("billing projection acknowledgement mismatch")
		}
		processed = len(ids)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return processed, nil
}

// claimBillingProjectionGuards handles only the reporting guard, under the
// caller's transaction and already-locked source rows. Immutable replays never
// change the guard or contribute to the bucket again.
func claimBillingProjectionGuards(tx *gorm.DB, events []BillingProjectionEvent) (map[string]bool, error) {
	if len(events) < 1 || len(events) > 128 {
		return nil, errors.New("projection guard batch must be between 1 and 128")
	}
	expected := make(map[string]string, len(events))
	orderedIDs := make([]string, 0, len(events))
	for _, event := range events {
		if _, duplicate := expected[event.RequestID]; duplicate {
			return nil, errors.New("duplicate billing projection guard request")
		}
		expected[event.RequestID] = event.PayloadHash
		orderedIDs = append(orderedIDs, event.RequestID)
	}
	sort.Strings(orderedIDs) // stable guard lock order; source traversal remains unchanged.
	values := make([]any, 0, 2*len(orderedIDs))
	for _, id := range orderedIDs {
		values = append(values, id, expected[id])
	}
	placeholders := strings.Repeat("(?,?),", len(orderedIDs)-1) + "(?,?)"
	var inserted []BillingProjectionApplied
	out := tx.Raw("INSERT INTO billing_projection_applied (request_id,payload_hash) VALUES "+placeholders+
		" ON CONFLICT (request_id) DO NOTHING RETURNING request_id,payload_hash", values...).Scan(&inserted)
	if out.Error != nil {
		return nil, out.Error
	}
	if len(inserted) > len(events) || out.RowsAffected != int64(len(inserted)) {
		return nil, errors.New("billing projection guard write result mismatch")
	}
	fresh := make(map[string]bool, len(inserted))
	for _, row := range inserted {
		hash, wanted := expected[row.RequestID]
		if !wanted || fresh[row.RequestID] || row.PayloadHash != hash {
			return nil, errors.New("billing projection guard write result mismatch")
		}
		fresh[row.RequestID] = true
	}
	replay := make([]string, 0, len(events)-len(fresh))
	for _, id := range orderedIDs {
		if !fresh[id] {
			replay = append(replay, id)
		}
	}
	if len(replay) == 0 {
		return fresh, nil
	}

	// Use a separate SELECT, not a single data-modifying CTE snapshot:
	// under READ COMMITTED an ON CONFLICT row can be committed by a
	// concurrent transaction yet not visible to the INSERT's own snapshot.
	var previous []BillingProjectionApplied
	if err := tx.Select("request_id", "payload_hash").Where("request_id IN ?", replay).Find(&previous).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(previous))
	for _, row := range previous {
		hash, wanted := expected[row.RequestID]
		if !wanted || fresh[row.RequestID] || seen[row.RequestID] {
			return nil, errors.New("billing projection guard replay result mismatch")
		}
		if row.PayloadHash != hash {
			return nil, errors.New("billing projection replay payload conflict")
		}
		seen[row.RequestID] = true
	}
	if len(seen) != len(replay) {
		return nil, gorm.ErrRecordNotFound
	}
	return fresh, nil
}
