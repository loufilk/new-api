package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Shared post-commit statistics consumer. The isolated fixture updates only
// lane totals. An independently qualified live capability also batches legacy
// counters under the same applied receipt; it never changes financial balances.
// Live settlement enqueues pending IDs atomically; discovery repairs the queue.
type billingLaneV1ProjectionStore struct {
	db  *gorm.DB
	cap billingLaneV1LabCapability
}

var errBillingLaneV1Projection = errors.New("incompatible sealed lane projection")

const billingLaneV1ProjectionBatchMax = 32

type billingLaneV1ProjectionApplied struct {
	RequestID        string `gorm:"primaryKey"`
	LaneID           string
	FundingEpoch     int64
	HolderGeneration int64
	UserID           int
	TokenID          int
	ChannelID        int
	ActualQuota      int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	EventHash        string
}

type billingLaneV1ProjectionBucket struct {
	LaneID           string
	FundingEpoch     int64
	HolderGeneration int64
	UserID           int
	TokenID          int
	ChannelID        int
	RequestCount     int64
	TotalQuota       int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

func laneV1ProjectionFromEvent(e billingLaneV1SettlementEvent) (billingLaneV1ProjectionApplied, error) {
	for _, counter := range []int{e.PaidAvailableBefore, e.PaidAvailableAfter, e.KeyAvailableBefore, e.KeyAvailableAfter,
		e.HeldBefore, e.HeldAfter, e.SpentBefore, e.SpentAfter, e.OpenBefore, e.OpenAfter} {
		if counter < 0 || counter > common.MaxQuota {
			return billingLaneV1ProjectionApplied{}, errBillingLaneV1Projection
		}
	}
	if !billingLaneV1ID.MatchString(e.RequestID) || !billingLaneV1ID.MatchString(e.LaneID) ||
		e.FundingEpoch < 1 || e.HolderGeneration < 1 || e.UserID < 1 || e.TokenID < 1 || e.ChannelID < 1 ||
		!billingLaneV1Fingerprint.MatchString(e.QuoteDigest) || e.ReservedQuota < 1 || e.ReservedQuota > common.MaxQuota ||
		e.ActualQuota < 1 || e.ActualQuota > e.ReservedQuota || e.PromptTokens < 1 || e.PromptTokens > common.MaxQuota ||
		e.CompletionTokens < 0 || e.CompletionTokens > common.MaxQuota || e.TotalTokens > common.MaxQuota ||
		int64(e.TotalTokens) != int64(e.PromptTokens)+int64(e.CompletionTokens) ||
		e.PaidAvailableBefore < 0 || e.PaidAvailableAfter < 0 || e.KeyAvailableBefore < 0 || e.KeyAvailableAfter < 0 ||
		e.HeldBefore < e.ReservedQuota || e.HeldAfter < 0 || e.SpentBefore < 0 || e.SpentAfter < 0 || e.OpenBefore < 1 || e.OpenAfter < 0 ||
		int64(e.PaidAvailableAfter) != int64(e.PaidAvailableBefore)+int64(e.ReservedQuota)-int64(e.ActualQuota) ||
		int64(e.KeyAvailableAfter) != int64(e.KeyAvailableBefore)+int64(e.ReservedQuota)-int64(e.ActualQuota) ||
		int64(e.HeldAfter) != int64(e.HeldBefore)-int64(e.ReservedQuota) ||
		int64(e.SpentAfter) != int64(e.SpentBefore)+int64(e.ActualQuota) || int64(e.OpenAfter) != int64(e.OpenBefore)-1 {
		return billingLaneV1ProjectionApplied{}, errBillingLaneV1Projection
	}
	// Version/domain framing plus every immutable event field. No prompt, raw
	// reply, usable credential or local observation timestamp enters the hash.
	raw, err := common.Marshal(struct {
		Version int
		Kind    string
		Event   billingLaneV1SettlementEvent
	}{1, "lane_settled_stats_only", e})
	if err != nil {
		return billingLaneV1ProjectionApplied{}, err
	}
	hash := sha256.Sum256(raw)
	return billingLaneV1ProjectionApplied{RequestID: e.RequestID, LaneID: e.LaneID,
		FundingEpoch: e.FundingEpoch, HolderGeneration: e.HolderGeneration, UserID: e.UserID, TokenID: e.TokenID,
		ChannelID: e.ChannelID, ActualQuota: int64(e.ActualQuota), PromptTokens: int64(e.PromptTokens),
		CompletionTokens: int64(e.CompletionTokens), TotalTokens: int64(e.TotalTokens), EventHash: hex.EncodeToString(hash[:])}, nil
}

func (s *billingLaneV1ProjectionStore) validate(ctx context.Context, limit int) error {
	if ctx == nil || s == nil || (s.cap.runtime == nil && !s.cap.isolatedFixture) || s.db == nil || s.db.Config == nil || s.db.Statement == nil ||
		s.db.Dialector == nil || s.db.Dialector.Name() != "postgres" || s.db.DryRun || s.db.Error != nil ||
		s.db.DisableNestedTransaction || s.db.Statement.ConnPool == nil || (s.cap.runtime == nil && common.RedisEnabled) {
		return errBillingLaneV1Sealed
	}
	if _, nested := s.db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return errBillingLaneV1Sealed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if limit < 1 || limit > billingLaneV1ProjectionBatchMax {
		return errBillingLaneV1Projection
	}
	return nil
}

type billingLaneV1DiscoveryPage struct {
	Scanned   int
	Enqueued  int
	SweepDone bool // stopped at that sweep's fixed bound, NOT caught up or drained
}

// discover advances a repeating keyset sweep, not a settlement commit cursor.
// Pin a finite upper key, inspect at most limit source IDs before testing
// eligibility and reset at its end. Even a late commit behind this cursor is
// discoverable next sweep. A page with no new queue items is never proof of
// convergence. Persist the queue entries and progress in the same transaction.
func (s *billingLaneV1ProjectionStore) discover(ctx context.Context, limit int) (billingLaneV1DiscoveryPage, error) {
	if err := s.validate(ctx, limit); err != nil {
		return billingLaneV1DiscoveryPage{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var page billingLaneV1DiscoveryPage
	err := s.db.Session(&gorm.Session{NewDB: true, Context: bounded}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1AuthorityTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL lock_timeout='250ms'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout='2s'").Error; err != nil {
			return err
		}
		const sweepTable = "public.billing_lane_projection_sweep_v1"
		if err := tx.Exec("INSERT INTO public.billing_lane_projection_sweep_v1(slot) VALUES (1) ON CONFLICT(slot) DO NOTHING").Error; err != nil {
			return err
		}
		var sweep struct{ RoundHighID, AfterRequestID string }
		if err := lockForUpdate(tx).Table(sweepTable).Where("slot=1").Take(&sweep).Error; err != nil {
			return err
		}
		high := sweep.RoundHighID
		if high == "" {
			var greatest struct{ RequestID string }
			read := tx.Raw(`SELECT request_id FROM public.billing_lane_settlement_events_v1
			 WHERE prepared_xid<>pg_current_xact_id() ORDER BY request_id DESC LIMIT 1`).Scan(&greatest)
			if read.Error != nil {
				return read.Error
			}
			if read.RowsAffected == 0 {
				page.SweepDone = true // snapshot only; a new event may commit immediately
				return nil
			}
			high = greatest.RequestID
		}
		if !billingLaneV1ID.MatchString(high) || (sweep.AfterRequestID != "" && !billingLaneV1ID.MatchString(sweep.AfterRequestID)) {
			return errBillingLaneV1Projection
		}
		// Keep a simple PK range for each variant. LIMIT applies to the source
		// page BEFORE checking two per-ID eligibility lookups; no OFFSET and
		// no search for N missing receipts through the whole retained history.
		// PostgreSQL decides physical index access; no constant page/IO claim.
		afterPredicate := ""
		args := []any{high}
		if sweep.AfterRequestID != "" {
			afterPredicate = " AND request_id > ?"
			args = append(args, sweep.AfterRequestID)
		}
		args = append(args, limit)
		var summary struct {
			Scanned, Enqueued int
			LastRequestID     string
		}
		out := tx.Raw(`WITH page AS MATERIALIZED (
		 SELECT request_id FROM public.billing_lane_settlement_events_v1
		 WHERE request_id <= ? AND prepared_xid<>pg_current_xact_id()`+afterPredicate+`
		 ORDER BY request_id LIMIT ?
		), enqueued AS (
		 INSERT INTO public.billing_lane_projection_pending_v1(request_id)
		 SELECT ids.request_id FROM page ids
		 WHERE (SELECT a.request_id FROM public.billing_lane_projection_applied_v1 a WHERE a.request_id=ids.request_id LIMIT 1) IS NULL
		 AND (SELECT p.request_id FROM public.billing_lane_projection_pending_v1 p WHERE p.request_id=ids.request_id LIMIT 1) IS NULL
		 ON CONFLICT(request_id) DO NOTHING RETURNING request_id
		)
		SELECT (SELECT count(*) FROM page) AS scanned,
		 (SELECT count(*) FROM enqueued) AS enqueued,
		 COALESCE((SELECT request_id FROM page ORDER BY request_id DESC LIMIT 1),'') AS last_request_id`, args...).Scan(&summary)
		if out.Error != nil {
			return out.Error
		}
		if out.RowsAffected != 1 || summary.Scanned < 0 || summary.Scanned > limit || summary.Enqueued < 0 || summary.Enqueued > summary.Scanned ||
			(summary.Scanned > 0 && !billingLaneV1ID.MatchString(summary.LastRequestID)) {
			return errBillingLaneV1Projection
		}
		page = billingLaneV1DiscoveryPage{Scanned: summary.Scanned, Enqueued: summary.Enqueued,
			SweepDone: summary.Scanned < limit || summary.LastRequestID == high}
		nextHigh, nextAfter := high, summary.LastRequestID
		if page.SweepDone {
			nextHigh, nextAfter = "", ""
		}
		out = tx.Table(sweepTable).Where("slot=1").Updates(map[string]any{"round_high_id": nextHigh, "after_request_id": nextAfter})
		if out.Error != nil {
			return out.Error
		}
		if out.RowsAffected != 1 {
			return errBillingLaneV1Projection
		}
		return nil
	})
	if err != nil {
		return billingLaneV1DiscoveryPage{}, err
	}
	if err := bounded.Err(); err != nil {
		return billingLaneV1DiscoveryPage{}, err
	}
	return page, nil
}

// project claims only pending rows. A crash, timeout, cancellation or commit
// ACK loss is retried by running the same pending scan, never by resending a
// model call or changing the financial owner. Any error returns zero counts,
// which is NOT proof the transaction rolled back. Duplicate pending repairs
// compare the exact retained receipt and never increment aggregates twice.
func (s *billingLaneV1ProjectionStore) project(ctx context.Context, limit int) (int, error) {
	if err := s.validate(ctx, limit); err != nil {
		return 0, err
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	processed := 0
	var publication fundedLaneV1CounterPublication
	err := s.db.Session(&gorm.Session{NewDB: true, Context: bounded}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1AuthorityTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL lock_timeout='250ms'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL statement_timeout='2s'").Error; err != nil {
			return err
		}
		var pending []struct{ RequestID string }
		if err := tx.Table("public.billing_lane_projection_pending_v1").
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Order("enqueued_at, request_id").Limit(limit).Find(&pending).Error; err != nil {
			return err
		}
		// Request guards must also be acquired in a common order after a manual
		// queue repair. The aggregation order below is independent of queue age.
		slices.SortFunc(pending, func(a, b struct{ RequestID string }) int {
			if a.RequestID < b.RequestID {
				return -1
			}
			if a.RequestID > b.RequestID {
				return 1
			}
			return 0
		})
		groups := make(map[string]*billingLaneV1ProjectionBucket, len(pending))
		for _, p := range pending {
			var event billingLaneV1SettlementEvent
			// No owner, wallet, Key or grant row locks or explicit event lock.
			// FKs may take KEY SHARE on the already committed immutable event;
			// that does not reacquire the financial hot rows. The event's own
			// commit invariant supplies settled authority.
			read := tx.Raw("SELECT * FROM public.billing_lane_settlement_events_v1 WHERE request_id=? AND prepared_xid<>pg_current_xact_id()", p.RequestID).Scan(&event)
			if read.Error != nil {
				return read.Error
			}
			if read.RowsAffected != 1 {
				return errBillingLaneV1Projection
			}
			applied, err := laneV1ProjectionFromEvent(event)
			if err != nil {
				return err
			}
			ins := tx.Table("public.billing_lane_projection_applied_v1").Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true,
			}).Create(&applied)
			if ins.Error != nil {
				return ins.Error
			}
			if ins.RowsAffected == 0 {
				var old billingLaneV1ProjectionApplied
				if err := tx.Table("public.billing_lane_projection_applied_v1").Where("request_id=?", p.RequestID).Take(&old).Error; err != nil {
					return err
				}
				if old != applied {
					return errBillingLaneV1Projection
				}
				continue
			}
			if ins.RowsAffected != 1 {
				return errBillingLaneV1Projection
			}
			keyRaw, err := common.Marshal([]any{applied.LaneID, applied.FundingEpoch, applied.HolderGeneration, applied.UserID, applied.TokenID, applied.ChannelID})
			if err != nil {
				return err
			}
			key := string(keyRaw)
			if groups[key] == nil {
				groups[key] = &billingLaneV1ProjectionBucket{LaneID: applied.LaneID, FundingEpoch: applied.FundingEpoch,
					HolderGeneration: applied.HolderGeneration, UserID: applied.UserID, TokenID: applied.TokenID, ChannelID: applied.ChannelID}
			}
			b := groups[key]
			// At most 32 int32-bounded events, so these int64 sums cannot wrap.
			b.RequestCount++
			b.TotalQuota += applied.ActualQuota
			b.PromptTokens += applied.PromptTokens
			b.CompletionTokens += applied.CompletionTokens
			b.TotalTokens += applied.TotalTokens
		}
		keys := make([]string, 0, len(groups))
		for key := range groups {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			b := groups[key]
			// PostgreSQL bigint overflow aborts this entire projection batch;
			// never clamp or publish a negative/corrupt historical statistic.
			out := tx.Exec(`INSERT INTO public.billing_lane_projection_totals_v1
			 (lane_id,funding_epoch,holder_generation,user_id,token_id,channel_id,request_count,total_quota,prompt_tokens,completion_tokens,total_tokens)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?)
			 ON CONFLICT (lane_id,funding_epoch,holder_generation,user_id,token_id,channel_id) DO UPDATE SET
			 request_count=billing_lane_projection_totals_v1.request_count+EXCLUDED.request_count,
			 total_quota=billing_lane_projection_totals_v1.total_quota+EXCLUDED.total_quota,
			 prompt_tokens=billing_lane_projection_totals_v1.prompt_tokens+EXCLUDED.prompt_tokens,
			 completion_tokens=billing_lane_projection_totals_v1.completion_tokens+EXCLUDED.completion_tokens,
			 total_tokens=billing_lane_projection_totals_v1.total_tokens+EXCLUDED.total_tokens`,
				b.LaneID, b.FundingEpoch, b.HolderGeneration, b.UserID, b.TokenID, b.ChannelID, b.RequestCount, b.TotalQuota, b.PromptTokens, b.CompletionTokens, b.TotalTokens)
			if out.Error != nil {
				return out.Error
			}
			if out.RowsAffected != 1 {
				return errBillingLaneV1Projection
			}
		}
		if s.cap.runtime != nil {
			var err error
			publication, err = applyFundedLaneV1CountersTx(tx, groups)
			if err != nil {
				return err
			}
		}
		for _, p := range pending {
			out := tx.Exec("DELETE FROM public.billing_lane_projection_pending_v1 WHERE request_id=?", p.RequestID)
			if out.Error != nil {
				return out.Error
			}
			if out.RowsAffected != 1 {
				return errBillingLaneV1Projection
			}
		}
		processed = len(pending)
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := bounded.Err(); err != nil {
		return 0, err
	}
	publication.publish()
	return processed, nil
}
