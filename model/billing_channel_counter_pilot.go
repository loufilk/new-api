//go:build newapi_channel_counter_pilot

package model

import (
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var channelCounterPilotTable = regexp.MustCompile("^pg_temp\\.[A-Za-z_][A-Za-z0-9_]{0,62}$")

// ApplyCompactChannelCounterFixtureTx is the channel-only arm of an isolated
// differential fixture. It is absent from ordinary builds, has no runtime
// callers, and refuses persistent or unqualified tables. The caller owns its
// transaction and must never attempt the old path after a CTE error.
func ApplyCompactChannelCounterFixtureTx(tx *gorm.DB, channelID, delta int) error {
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Statement.Context == nil ||
		tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun ||
		delta < -common.MaxQuota || delta > common.MaxQuota {
		return errors.New("invalid channel counter fixture adjustment")
	}
	if tx.Error != nil {
		return tx.Error
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return errors.New("channel counter fixture requires an existing transaction")
	}
	if err := tx.Statement.Context.Err(); err != nil {
		return err
	}
	if channelID <= 0 || delta == 0 {
		return nil
	}
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(&Channel{}); err != nil {
		return err
	}
	if !channelCounterPilotTable.MatchString(stmt.Schema.Table) {
		return errors.New("channel counter fixture requires a trusted temporary Channel table")
	}
	table := stmt.Quote(clause.Table{Name: stmt.Schema.Table})
	var comparison string
	var boundary int64
	if delta > 0 {
		comparison, boundary = "<=", math.MaxInt64-int64(delta)
	} else {
		comparison, boundary = ">=", math.MinInt64-int64(delta)
	}
	// GORM reads SQL NULL into a fresh Go int64 as 0. Coalesce only for
	// comparison; the old UPDATE adds to the original SQL value (NULL
	// stays NULL). One materialized row lock precedes the guarded UPDATE.
	query := fmt.Sprintf(`
WITH locked AS MATERIALIZED (
    SELECT "id", COALESCE("used_quota", 0::bigint) %s ?::bigint AS allowed
    FROM %s WHERE "id" = ?::bigint ORDER BY "id" LIMIT 1 FOR UPDATE
),
applied AS (
    UPDATE %s AS channel
    SET "used_quota" = channel."used_quota" + ?::bigint
    FROM locked WHERE channel."id" = locked."id" AND locked.allowed
    RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM locked), COALESCE((SELECT allowed FROM locked), false),
       (SELECT count(*) FROM applied)`, comparison, table, table)
	rows, err := tx.Raw(query, boundary, channelID, int64(delta)).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("channel counter fixture did not return status")
	}
	var available, allowed bool
	var updated int64
	if err := rows.Scan(&available, &allowed, &updated); err != nil {
		return err
	}
	if rows.Next() {
		return errors.New("channel counter fixture returned multiple status rows")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	switch {
	case !available && !allowed && updated == 0:
		return nil // Missing/deleted channel has no counter to restore.
	case available && !allowed && updated == 0:
		return errors.New("task channel accounting adjustment would overflow")
	case available && allowed && updated != 1:
		return fmt.Errorf("task channel accounting update affected %d rows", updated)
	case available && allowed && updated == 1:
		return nil
	default:
		return errors.New("inconsistent channel counter fixture status")
	}
}
