package model

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var errBillingLaneV1UsedReadback = errors.New("used-lane PostgreSQL snapshot not confirmed")

// An observation of one committed READ ONLY snapshot, not an authorization,
// close receipt, writer fence or assertion that the grant remains current.
type billingLaneV1UsedReadback struct {
	ObservedAt time.Time
	billingLaneV1UsedPaidAssessment
}

// readIsolatedBillingLaneV1Used accepts an independently qualified, dedicated
// native PostgreSQL connection to an isolated fixture. It does not open a
// connection, use global DB, install schema or log evidence. The supplied
// cohort identity is the grant's original binding, never a list of requests.
// A later close transaction must independently fence writers and re-read its
// own evidence under its own lock. No caller can turn this value into a credit.
func readIsolatedBillingLaneV1Used(ctx context.Context, conn *sql.Conn, database, role string, b billingLaneV1Binding) (billingLaneV1UsedReadback, error) {
	var zero billingLaneV1UsedReadback
	if ctx == nil || conn == nil || ctx.Err() != nil || !b.valid() ||
		!strings.HasPrefix(database, "newapi_lane_fixture_") || !projectionReadbackIdentity.MatchString(database) ||
		!projectionReadbackIdentity.MatchString(role) {
		return zero, errBillingLaneV1UsedReadback
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := conn.Raw(func(driverConn any) error {
		if _, ok := driverConn.(*stdlib.Conn); !ok {
			return errBillingLaneV1UsedReadback
		}
		return nil
	}); err != nil || ctx.Err() != nil {
		return zero, errBillingLaneV1UsedReadback
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return zero, errBillingLaneV1UsedReadback
	}
	defer tx.Rollback()
	// Local limits supplement native driver cancellation. The caller must
	// independently bound network/driver cleanup (sql.Tx.Commit has no ctx).
	// row_security=off refuses a filtered partial inventory, not RLS checks.
	for _, query := range []string{
		"SET LOCAL statement_timeout = '4s'",
		"SET LOCAL lock_timeout = '1s'",
		"SET LOCAL idle_in_transaction_session_timeout = '5s'",
		"SET LOCAL row_security = off",
		"SET LOCAL search_path = pg_catalog",
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return zero, errBillingLaneV1UsedReadback
		}
	}
	var observedAt time.Time
	var identityOK bool
	err = tx.QueryRowContext(ctx, `SELECT pg_catalog.transaction_timestamp(),
	pg_catalog.current_database()=$1 AND current_user=$2 AND session_user=$2
	AND pg_catalog.current_setting('transaction_isolation')='repeatable read'
	AND pg_catalog.current_setting('transaction_read_only')='on'
	AND NOT pg_catalog.pg_is_in_recovery()
	AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication)
	FROM pg_catalog.pg_roles r WHERE r.rolname=current_user`, database, role).Scan(&observedAt, &identityOK)
	if err != nil || !identityOK || observedAt.IsZero() {
		return zero, errBillingLaneV1UsedReadback
	}
	// Refuse partial schemas, views/foreign/temporary tables and inheritance.
	// This is no substitute for independent identity and schema provenance.
	var relations int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_catalog.pg_class c
	JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
	WHERE n.nspname='public' AND c.relkind='r' AND c.relpersistence='p'
	AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid=c.oid OR i.inhparent=c.oid)
	AND NOT pg_catalog.pg_has_role(c.relowner,'MEMBER')
	AND NOT pg_catalog.has_table_privilege(c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
	AND NOT pg_catalog.has_any_column_privilege(c.oid,'INSERT,UPDATE')
	AND c.relname IN ('billing_lane_grants_v1','billing_lane_controls_v1','billing_lane_transfers_v1',
	'billing_lane_returns_v1','billing_finalizations','billing_lane_usage_evidence_v1',
	'billing_lane_settlement_events_v1','billing_lane_cancellation_events_v1',
	'balance_ledger_operations','balance_ledger')`).Scan(&relations)
	if err != nil || relations != 10 {
		return zero, errBillingLaneV1UsedReadback
	}
	// Reuse the existing row codecs on the same transaction; no second DB
	// session, fallback, dynamic identifier, or auto-migration is involved.
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: tx}), &gorm.Config{
		DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Discard,
	})
	if err != nil || db.Statement == nil || db.Statement.ConnPool != tx {
		return zero, errBillingLaneV1UsedReadback
	}
	inventory, err := readStoppedBillingLaneV1Inventory(db.WithContext(ctx), b)
	if err != nil {
		return zero, errBillingLaneV1UsedReadback
	}
	assessment, err := assessObservedBillingLaneV1Inventory(inventory)
	if err != nil || ctx.Err() != nil || tx.Commit() != nil || ctx.Err() != nil {
		return zero, errBillingLaneV1UsedReadback
	}
	return billingLaneV1UsedReadback{ObservedAt: observedAt, billingLaneV1UsedPaidAssessment: assessment}, nil
}

// The caller above binds db to the validated native, bounded transaction. No
// generation/source/state filters may hide a malformed owner for this epoch.
// Limit with one additional row to detect overflow, never certify a subset.
func readStoppedBillingLaneV1Inventory(db *gorm.DB, b billingLaneV1Binding) (billingLaneV1UsedPaidInventory, error) {
	s, err := readBillingLaneV1TerminalInventory(db, b)
	if err != nil || s.Grant.Phase != "stopped" ||
		s.Control.LastEpoch != b.Epoch || s.Control.LastGeneration != b.Generation {
		return billingLaneV1UsedPaidInventory{}, errBillingLaneV1UsedReadback
	}
	return s, nil
}

// A closed-generation replay also needs the same retained original records.
// Phase and current-generation policy are checked by each caller; loading
// history does not authorize a new credit or manufacture a stopped grant.
func readBillingLaneV1TerminalInventory(db *gorm.DB, b billingLaneV1Binding) (billingLaneV1UsedPaidInventory, error) {
	var s billingLaneV1UsedPaidInventory
	failed := func() (billingLaneV1UsedPaidInventory, error) {
		return billingLaneV1UsedPaidInventory{}, errBillingLaneV1UsedReadback
	}
	var grants []struct {
		Grant             billingLaneV1Grant `gorm:"embedded"`
		FundingTransferID string
	}
	if err := db.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).
		Limit(2).Find(&grants).Error; err != nil || len(grants) != 1 {
		return failed()
	}
	s.Grant, s.LinkedFundingID = grants[0].Grant, grants[0].FundingTransferID
	if !s.Grant.valid() || !s.Grant.Binding.same(b) || (s.Grant.Phase != "stopped" && s.Grant.Phase != "drained") ||
		s.Grant.Held != 0 || s.Grant.OpenRequests != 0 || !billingLaneV1ID.MatchString(s.LinkedFundingID) {
		return failed()
	}
	var controls []billingLaneV1Control
	if err := db.Table("public.billing_lane_controls_v1").Where("lane_id=?", b.LaneID).
		Limit(2).Find(&controls).Error; err != nil || len(controls) != 1 {
		return failed()
	}
	s.Control = controls[0]
	if s.Control.LastEpoch < b.Epoch || s.Control.LastGeneration < b.Generation {
		return failed()
	}
	var transfers []billingLaneV1Transfer
	if err := db.Table("public.billing_lane_transfers_v1").Where(
		"(lane_id=? AND funding_epoch=?) OR transfer_id=?", b.LaneID, b.Epoch, s.LinkedFundingID).
		Limit(2).Find(&transfers).Error; err != nil || len(transfers) != 1 {
		return failed()
	}
	s.Funding = transfers[0]
	if s.Funding.TransferID != s.LinkedFundingID || !s.Funding.Binding.same(b) || s.Funding.LedgerOperationID <= 0 {
		return failed()
	}
	var returned []string
	if err := db.Table("public.billing_lane_returns_v1").Where(
		"(lane_id=? AND funding_epoch=?) OR funding_transfer_id=?", b.LaneID, b.Epoch, s.LinkedFundingID).
		Limit(1).Pluck("return_id", &returned).Error; err != nil || len(returned) != 0 {
		return failed()
	}
	fundingKey := billingLaneV1FundingEntry(b, s.LinkedFundingID, s.Funding.Amount).IdempotencyKey
	var headers []BalanceLedgerOperation
	if err := db.Table("public.balance_ledger_operations").Where("id=? OR idempotency_key=?",
		s.Funding.LedgerOperationID, fundingKey).Limit(2).Find(&headers).Error; err != nil || len(headers) != 1 {
		return failed()
	}
	s.FundingOperation = headers[0]
	if err := db.Table("public.balance_ledger").Select(
		"id, operation_id, idempotency_key, user_id, account, delta, balance_before, balance_after, total_before, total_after, reason, reference_type, reference_id, request_id, operator_id").Where(
		"operation_id=? OR idempotency_key=? OR (reference_type='lane_allocation' AND reference_id=?)",
		s.Funding.LedgerOperationID, fundingKey, s.LinkedFundingID).Limit(2).Find(&s.FundingRows).Error; err != nil || len(s.FundingRows) != 1 {
		return failed()
	}

	if err := db.Table("public.billing_finalizations").Select(`request_id, source, state, user_id, token_id, token_fingerprint,
		source_held, pre_consumed, token_held, paid, bonus, reward, subscription_id, subscription_period,
		task_id, task_public_id, next_retry_at, settlement_log_retry_at, actual_quota, lane_id_v1, lane_epoch_v1,
		lane_generation_v1, lane_token_revision_v1, lane_user_auth_version_v1, lane_user_revision_v1,
		CASE WHEN settlement_recovery='' THEN '' ELSE 'unexpected' END AS settlement_recovery,
		CASE WHEN octet_length(lane_quote_v1::text)<=4096 THEN lane_quote_v1 ELSE null END AS lane_quote_v1`).
		Where("lane_id_v1=? AND lane_epoch_v1=?", b.LaneID, b.Epoch).
		Order("request_id").Limit(billingLaneV1UsedInventoryMax + 1).Find(&s.Owners).Error; err != nil {
		return failed()
	}
	ids, err := observedBillingLaneV1OwnerIDs(s.Owners, b)
	if err != nil {
		return failed()
	}
	// Usage is attached by the common request PK. Terminal records also
	// carry lane+epoch; read the union to expose extra or misbound events.
	limit := len(ids) + 1
	if err := db.Table("public.billing_lane_usage_evidence_v1").Where("request_id IN ?", ids).
		Limit(limit).Find(&s.Usage).Error; err != nil || len(s.Usage) > len(ids) {
		return failed()
	}
	for _, q := range []struct {
		table string
		dest  any
	}{
		{"public.billing_lane_settlement_events_v1", &s.Settlements},
		{"public.billing_lane_cancellation_events_v1", &s.Cancellations},
	} {
		result := db.Table(q.table).Where("(lane_id=? AND funding_epoch=?) OR request_id IN ?", b.LaneID, b.Epoch, ids).Limit(limit).Find(q.dest)
		if result.Error != nil || result.RowsAffected > int64(len(ids)) {
			return failed()
		}
	}
	// The scoped paid lane permits no ordinary root-wallet debit/refund on
	// these request IDs. Read only a witness, never unrelated ledger content.
	if err := db.Table("public.balance_ledger").Select("id").
		Where("request_id IN ? OR (reference_type='relay' AND reference_id IN ?)", ids, ids).
		Limit(1).Find(&s.RelatedRootRows).Error; err != nil {
		return failed()
	}
	return s, nil
}

func observedBillingLaneV1OwnerIDs(owners []billingLaneV1Owner, b billingLaneV1Binding) ([]string, error) {
	if len(owners) == 0 || len(owners) > billingLaneV1UsedInventoryMax {
		return nil, errBillingLaneV1UsedReadback
	}
	ids := make([]string, 0, len(owners))
	for _, o := range owners {
		if !o.matches(b) || !billingLaneV1ID.MatchString(o.RequestID) ||
			(o.State != "lane_settled_v1" && o.State != "lane_refunded_v1") {
			return nil, errBillingLaneV1UsedReadback
		}
		ids = append(ids, o.RequestID)
	}
	// The pure checker uses Go byte ordering, not the database's collation.
	slices.Sort(ids)
	for i := 1; i < len(ids); i++ {
		if ids[i-1] == ids[i] {
			return nil, errBillingLaneV1UsedReadback
		}
	}
	return ids, nil
}

func assessObservedBillingLaneV1Inventory(s billingLaneV1UsedPaidInventory) (billingLaneV1UsedPaidAssessment, error) {
	var err error
	// Ignore any caller's claimed set. Include each persisted owner fetched
	// for the original epoch, including zero-cost cancellation owners.
	s.ClaimedRequestIDs, err = observedBillingLaneV1OwnerIDs(s.Owners, s.Grant.Binding)
	if err != nil {
		return billingLaneV1UsedPaidAssessment{}, err
	}
	return assessOfflineBillingLaneV1UsedPaidInventory(s)
}
