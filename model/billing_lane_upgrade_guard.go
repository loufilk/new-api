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
	if db == nil || db.Dialector == nil {
		return errors.New("lane upgrade preflight: database unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db = db.WithContext(ctx)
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
