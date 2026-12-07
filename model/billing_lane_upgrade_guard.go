package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

var ErrUnsupportedBillingLaneState = errors.New("existing lane accounting requires its compatible owner and recovery build")

// The sealed lane implementation is not enrolled in ordinary credential,
// recovery or dispatch paths. Refuse to migrate/serve a database that already
// contains lane accounting instead of silently abandoning those obligations.
// Empty prepared tables remain valid. This check never edits financial state.
func CheckUnsupportedBillingLaneState(db *gorm.DB) error {
	return checkUnsupportedBillingLaneState(db, nil)
}

// Only the serving initializer can supply a runtime already qualified against
// the actual executable and independent database/role/epoch installation. A
// manifest flag never makes sealed, unknown-version or invisible state usable.
func checkUnsupportedBillingLaneState(db *gorm.DB, runtime *FundedLaneRuntimeV1) error {
	if db == nil || db.Dialector == nil {
		return errors.New("lane upgrade preflight: database unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db = db.WithContext(ctx)
	qualified := runtime != nil && runtime.valid() && db.Config != nil &&
		db.Config.ConnPool == ordinaryBillingAdmissionMainPool(DB)
	if runtime != nil && !qualified {
		return ErrUnsupportedBillingLaneState
	}
	type relation struct {
		SchemaName       string
		TableName        string
		RelationKind     string
		RowSecurity      bool
		ForceRowSecurity bool
	}
	var relations []relation
	if db.Dialector.Name() == "postgres" {
		// Catalog visibility includes unreadable relations. The lane primitives
		// qualify public explicitly, so a changed search_path cannot hide them.
		if err := db.Raw(`SELECT n.nspname AS schema_name, c.relname AS table_name,
c.relkind::text AS relation_kind, c.relrowsecurity AS row_security,
c.relforcerowsecurity AS force_row_security
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
WHERE c.relkind IN ('r','p','v','m','f') AND
(n.nspname='public' OR pg_catalog.pg_table_is_visible(c.oid))`).Scan(&relations).Error; err != nil {
			return fmt.Errorf("%w: unable to inspect lane schema", ErrUnsupportedBillingLaneState)
		}
	} else {
		tables, err := db.Migrator().GetTables()
		if err != nil {
			return fmt.Errorf("%w: unable to inspect lane schema", ErrUnsupportedBillingLaneState)
		}
		for _, table := range tables {
			relations = append(relations, relation{TableName: table})
		}
	}
	identifier := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	for _, item := range relations {
		laneTable := strings.HasPrefix(item.TableName, "billing_lane_")
		if !laneTable && item.TableName != "billing_finalizations" {
			continue
		}
		if db.Dialector.Name() == "postgres" &&
			(item.RelationKind != "r" && item.RelationKind != "p" || item.RowSecurity || item.ForceRowSecurity) {
			return fmt.Errorf("%w: lane visibility is not authoritative", ErrUnsupportedBillingLaneState)
		}
		if !identifier.MatchString(item.TableName) || item.SchemaName != "" && !identifier.MatchString(item.SchemaName) {
			return fmt.Errorf("%w: unsupported schema identifier", ErrUnsupportedBillingLaneState)
		}
		table := item.TableName
		if item.SchemaName != "" {
			table = item.SchemaName + "." + table
		}
		query := db.Session(&gorm.Session{NewDB: true}).WithContext(ctx).Table(table).Select("1").Limit(1)
		if !laneTable {
			query = query.Where("source LIKE ? OR state LIKE ?", "lane%", "lane%")
			if qualified && item.SchemaName == "public" {
				query = query.Where("(source IS DISTINCT FROM ? OR state IS NULL OR state NOT IN ?)", billingLaneV1Source,
					[]string{"lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_observed_v1", "lane_review_v1", "lane_settled_v1", "lane_refunded_v1"})
			}
		} else if qualified && item.SchemaName == "public" && fundedLaneV1ServingTable(item.TableName) {
			continue
		}
		var rows []int
		if err := query.Scan(&rows).Error; err != nil {
			return fmt.Errorf("%w: cannot inspect %s", ErrUnsupportedBillingLaneState, item.TableName)
		}
		if len(rows) != 0 {
			return fmt.Errorf("%w: retained records in %s", ErrUnsupportedBillingLaneState, item.TableName)
		}
	}
	return nil
}

func fundedLaneV1ServingTable(name string) bool {
	switch name {
	case "billing_lane_grants_v1", "billing_lane_controls_v1", "billing_lane_transfers_v1", "billing_lane_returns_v1",
		"billing_lane_usage_evidence_v1", "billing_lane_settlement_events_v1", "billing_lane_cancellation_events_v1",
		"billing_lane_projection_pending_v1", "billing_lane_projection_sweep_v1", "billing_lane_projection_applied_v1",
		"billing_lane_projection_totals_v1", "billing_lane_used_returns_v1", "billing_lane_log_pending_v1":
		return true
	}
	return false
}
