package main

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	inventoryPageLimit = 128
	inventoryRowLimit  = 4096
	secondsInDay       = 86400
)

var errInventory = errors.New("billing history inventory unavailable")

// The request ID is kept in memory only for PK keyset pagination. Never log a
// row, cursor, planner output or a driver diagnostic. Terminal row state still
// carries durable request idempotency; NONE of these buckets approves removal.
type inventoryRow struct {
	requestID                        *string
	state, source                    *string
	created, updated, next, logRetry *int64
	taskBinding, recovery            *bool
}

type inventoryStates struct {
	Settled          int `json:"settled"`
	Refunded         int `json:"refunded"`
	TaskOwned        int `json:"task_owned"`
	Held             int `json:"held"`
	DeliveryUnknown  int `json:"delivery_unknown"`
	SettlementReview int `json:"settlement_review"`
	RefundPending    int `json:"refund_pending_or_review"`
	LaneOwner        int `json:"lane_owner"`
	OtherOrUnknown   int `json:"other_or_unknown"`
}

type inventorySources struct {
	Wallet         int `json:"wallet"`
	Subscription   int `json:"subscription"`
	OtherOrUnknown int `json:"other_or_unknown"`
}

type inventoryAges struct {
	Under30     int `json:"under_30_days"`
	Days30To89  int `json:"30_to_89_days"`
	Days90To364 int `json:"90_to_364_days"`
	AtLeast365  int `json:"at_least_365_days"`
	Unknown     int `json:"unknown"`
}

type inventoryBlockers struct {
	OpenOrUnknownOwner        int `json:"open_or_unknown_owner"`
	SubscriptionOwnerIncluded int `json:"subscription_idempotency_owner_included"`
	TaskBinding               int `json:"task_binding"`
	NextRetry                 int `json:"next_retry"`
	LogRetry                  int `json:"settlement_log_retry"`
	RecoveryPayloadPresent    int `json:"recovery_payload_present"`
	NullFields                int `json:"rows_with_null_fields"`
	InvalidID                 int `json:"invalid_id"`
	InvalidTime               int `json:"invalid_time"`
}

type inventoryReport struct {
	SourceRevision             string            `json:"source_revision"`
	ServerVersion              int               `json:"postgresql_server_version_num"`
	ReadOnlySnapshotConfirmed  bool              `json:"repeatable_read_only_snapshot_confirmed"`
	PrimaryIndexVerified       bool              `json:"primary_index_verified"`
	PageLimit                  int               `json:"page_limit"`
	RowLimit                   int               `json:"row_limit"`
	Rows                       int               `json:"rows"`
	Pages                      int               `json:"pages"`
	SnapshotExhausted          bool              `json:"snapshot_exhausted"`
	BoundedPrefixOnly          bool              `json:"bounded_prefix_only"`
	States                     inventoryStates   `json:"states"`
	Sources                    inventorySources  `json:"sources"`
	TerminalLastUpdateAgeProxy inventoryAges     `json:"settled_refunded_last_update_age_proxy"`
	Blockers                   inventoryBlockers `json:"blockers"`
	EstimatedLive              *int64            `json:"pg_stat_estimated_live_rows"`
	EstimatedDead              *int64            `json:"pg_stat_estimated_dead_rows"`
	ArchiveAuthorized          bool              `json:"archive_authorized"`
	DeletionAuthorized         bool              `json:"deletion_authorized"`
}

type inventoryScanner struct {
	report       inventoryReport
	cursor       string
	hasCursor    bool
	finished     bool
	snapshotUnix int64
	seen         map[string]struct{}
}

func newInventoryScanner(snapshotUnix int64) (*inventoryScanner, error) {
	if snapshotUnix <= 0 {
		return nil, errInventory
	}
	return &inventoryScanner{
		report:       inventoryReport{PageLimit: inventoryPageLimit, RowLimit: inventoryRowLimit},
		snapshotUnix: snapshotUnix, seen: make(map[string]struct{}),
	}, nil
}

func (s *inventoryScanner) nextLimit() int {
	if s == nil || s.finished {
		return 0
	}
	// The extra row determines whether a page or sample end was reached; it
	// is deliberately neither counted nor consumed as the next PK cursor.
	return min(inventoryPageLimit, inventoryRowLimit-s.report.Rows) + 1
}

// applyPage expects the actual fixed PK ascending result in the same snapshot.
// Collation ordering is PostgreSQL's, not byte ordering. Refuse repeated keys
// or a driver returning more than the bound; no partial result is published.
func (s *inventoryScanner) applyPage(rows []inventoryRow) error {
	limit := s.nextLimit()
	if limit <= 1 || len(rows) > limit {
		return errInventory
	}
	s.report.Pages++
	take := min(len(rows), limit-1)
	for _, row := range rows[:take] {
		if row.requestID == nil {
			// A non-null canonical PK is required for reliable paging.
			return errInventory
		}
		id := *row.requestID
		if _, duplicate := s.seen[id]; duplicate {
			return errInventory
		}
		s.seen[id] = struct{}{}
		s.cursor, s.hasCursor = id, true // even a legacy empty key advances logically
		s.add(row)
	}
	if len(rows) == limit {
		lookahead := rows[take].requestID
		if lookahead == nil {
			return errInventory
		}
		if _, duplicate := s.seen[*lookahead]; duplicate {
			return errInventory
		}
	}
	if len(rows) < limit {
		s.finished, s.report.SnapshotExhausted = true, true
	} else if s.report.Rows == inventoryRowLimit {
		s.finished, s.report.BoundedPrefixOnly = true, true
	}
	return nil
}

func valueString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *inventoryScanner) add(row inventoryRow) {
	r := &s.report
	r.Rows++
	id := valueString(row.requestID)
	// Match the original receipt's byte limit, not varchar's character limit.
	if id == "" || strings.TrimSpace(id) != id || !utf8.ValidString(id) || len(id) > 64 {
		r.Blockers.InvalidID++
	}
	if row.state == nil || row.source == nil || row.created == nil || row.updated == nil || row.next == nil || row.logRetry == nil || row.taskBinding == nil || row.recovery == nil {
		r.Blockers.NullFields++
	}
	switch valueString(row.source) {
	case "wallet":
		r.Sources.Wallet++
	case "subscription":
		r.Sources.Subscription++
		r.Blockers.SubscriptionOwnerIncluded++
	default:
		r.Sources.OtherOrUnknown++
	}
	terminal := false
	switch valueString(row.state) {
	case "settled":
		r.States.Settled++
		terminal = true
	case "refunded":
		r.States.Refunded++
		terminal = true
	case "task_owned":
		r.States.TaskOwned++
	case "held_v2":
		r.States.Held++
	case "delivery_unknown_v2", "held_unknown", "unknown":
		r.States.DeliveryUnknown++
	case "settlement_review_v2":
		r.States.SettlementReview++
	case "refund_pending", "refund_ready_v2", "refund_review_v2":
		r.States.RefundPending++
	case "lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_observed_v1", "lane_settled_v1", "lane_refunded_v1", "lane_review_v1":
		r.States.LaneOwner++
	default:
		r.States.OtherOrUnknown++
	}
	if !terminal {
		r.Blockers.OpenOrUnknownOwner++
	}
	if row.taskBinding != nil && *row.taskBinding {
		r.Blockers.TaskBinding++
	}
	if row.recovery != nil && *row.recovery {
		r.Blockers.RecoveryPayloadPresent++
	}
	if row.next != nil && *row.next > 0 {
		r.Blockers.NextRetry++
	}
	if row.logRetry != nil && *row.logRetry > 0 {
		r.Blockers.LogRetry++
	}
	validUpdate := row.updated != nil && *row.updated > 0 && *row.updated <= s.snapshotUnix
	validChronology := row.created == nil || (validUpdate && *row.created > 0 && *row.created <= *row.updated)
	if (row.created != nil && (*row.created <= 0 || *row.created > s.snapshotUnix)) ||
		(row.updated != nil && !validUpdate) ||
		(row.created != nil && row.updated != nil && *row.updated < *row.created) ||
		(row.next != nil && *row.next < 0) || (row.logRetry != nil && *row.logRetry < 0) {
		r.Blockers.InvalidTime++
	}
	if !terminal {
		return
	}
	if !validUpdate || !validChronology {
		r.TerminalLastUpdateAgeProxy.Unknown++
		return
	}
	days := (s.snapshotUnix - *row.updated) / secondsInDay
	switch {
	case days < 30:
		r.TerminalLastUpdateAgeProxy.Under30++
	case days < 90:
		r.TerminalLastUpdateAgeProxy.Days30To89++
	case days < 365:
		r.TerminalLastUpdateAgeProxy.Days90To364++
	default:
		r.TerminalLastUpdateAgeProxy.AtLeast365++
	}
}
