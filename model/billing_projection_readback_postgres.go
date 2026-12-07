package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/pkg/billingprojection"
)

var (
	projectionReadbackIdentity  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,62}$`)
	ErrProjectionReadbackSource = errors.New("PostgreSQL projection sample not confirmed")
)

// BillingProjectionPostgresReadback is an opt-in, fixed-purpose reader. It never
// opens a database, borrows model.DB, changes roles, migrates, or contacts CH.
// Its injected connection must already be dedicated to an independently checked
// SELECT-only login on the intended source. Matching names and READ ONLY are
// necessary checks, NOT proof of endpoint ownership or least-privilege grants.
// The caller owns the connection and must not share it concurrently.
type BillingProjectionPostgresReadback struct {
	conn     *sql.Conn
	database string
	role     string
	target   billingprojection.ClickHouseTarget
}

func (BillingProjectionPostgresReadback) String() string {
	return "PostgreSQL projection readback (redacted)"
}
func (r BillingProjectionPostgresReadback) GoString() string { return r.String() }

// NewBillingProjectionPostgresReadback performs only argument validation. The
// narrow identifier grammar is intentional; no supplied value enters SQL text.
// public is the sole supported source schema. Other schemas require a separately
// reviewed implementation, not search_path changes or a discovered fallback.
func NewBillingProjectionPostgresReadback(conn *sql.Conn, database, role string, target billingprojection.ClickHouseTarget) (*BillingProjectionPostgresReadback, error) {
	if conn == nil || !projectionReadbackIdentity.MatchString(database) || !projectionReadbackIdentity.MatchString(role) ||
		!projectionDigest.MatchString(target.DestinationHash()) || target.Namespace() == "" {
		return nil, ErrProjectionReadbackSource
	}
	return &BillingProjectionPostgresReadback{conn: conn, database: database, role: role, target: target}, nil
}

var _ billingprojection.VerifyPGReadPort = (*BillingProjectionPostgresReadback)(nil)

// ReadCommittedProjectionSample observes one short committed PG snapshot. A
// successful result is returned only after its read-only transaction commits;
// future CH reads must start afterwards. A failed/cancelled/uncertain read returns
// NO evidence and must not be filled using a different snapshot or a retry.
// This sample is not a full ledger audit or a simultaneous PG/CH snapshot.
func (r *BillingProjectionPostgresReadback) ReadCommittedProjectionSample(ctx context.Context, cohort billingprojection.VerifyCohort) (billingprojection.VerifyPGRead, error) {
	var zero billingprojection.VerifyPGRead
	if r == nil || r.conn == nil || ctx == nil {
		return zero, ErrProjectionReadbackSource
	}
	ids, binding := cohort.RequestIDs(), cohort.Binding()
	canonical, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{Binding: binding, RequestIDs: ids})
	if err != nil || !slices.Equal(ids, canonical.RequestIDs()) || binding.Namespace != r.target.Namespace() ||
		binding.DestinationHash != r.target.DestinationHash() {
		return zero, ErrProjectionReadbackSource
	}
	// Bounds BEGIN/reads/validation and rejects canceled COMMIT results. The
	// database/sql driver Commit/Rollback methods have no context parameter;
	// independently configured driver/network timeouts must bound those calls.
	// A caller's earlier deadline wins. No DSN/driver detail escapes.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := r.conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return zero, ErrProjectionReadbackSource
	}
	defer tx.Rollback()
	// Server-side limits supplement driver cancellation. They change only this
	// transaction's settings; there is no SET ROLE/search_path or data mutation.
	for _, query := range []string{
		"SET LOCAL statement_timeout = '4s'",
		"SET LOCAL lock_timeout = '1s'",
		"SET LOCAL idle_in_transaction_session_timeout = '5s'",
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return zero, ErrProjectionReadbackSource
		}
	}
	var database, role, sessionRole, isolation, readOnly string
	var superuser, bypassRLS, createRole, createDB, replication bool
	err = tx.QueryRowContext(ctx, `SELECT pg_catalog.current_database(), current_user, session_user,
 pg_catalog.current_setting('transaction_isolation'), pg_catalog.current_setting('transaction_read_only'),
 r.rolsuper, r.rolbypassrls, r.rolcreaterole, r.rolcreatedb, r.rolreplication
 FROM pg_catalog.pg_roles AS r WHERE r.rolname = current_user`).Scan(
		&database, &role, &sessionRole, &isolation, &readOnly,
		&superuser, &bypassRLS, &createRole, &createDB, &replication)
	if err != nil || database != r.database || role != r.role || sessionRole != r.role ||
		isolation != "repeatable read" || readOnly != "on" || superuser || bypassRLS || createRole || createDB || replication {
		return zero, ErrProjectionReadbackSource
	}
	// Fetch by sink ID, not destination hash: a mismatched stored registration
	// must be observed and rejected, never hidden by an extra WHERE predicate.
	sinkRows, err := tx.QueryContext(ctx, `SELECT sink_id, destination_hash FROM public.billing_projection_sinks WHERE sink_id = $1 LIMIT 2`, binding.SinkID)
	if err != nil {
		return zero, ErrProjectionReadbackSource
	}
	var bound BillingProjectionSink
	count := 0
	for sinkRows.Next() {
		count++
		if count > 1 || sinkRows.Scan(&bound.SinkID, &bound.DestinationHash) != nil {
			sinkRows.Close()
			return zero, ErrProjectionReadbackSource
		}
	}
	readErr, closeErr := sinkRows.Err(), sinkRows.Close()
	if count != 1 || readErr != nil || closeErr != nil || bound.SinkID != binding.SinkID || bound.DestinationHash != r.target.DestinationHash() {
		return zero, ErrProjectionReadbackSource
	}
	args := make([]any, 0, len(ids)+1)
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		args = append(args, id)
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	args = append(args, len(ids)+1)
	// Read the original private digest and Key binding for validation. Do not
	// substitute delivery ACKs, aggregate rows, an HTTP-export hash or OFFSET.
	query := `SELECT request_id, user_id, token_id, source, actual_quota, settled_at, version, payload_hash
 FROM public.billing_projection_events WHERE request_id IN (` + strings.Join(placeholders, ",") +
		`) ORDER BY request_id LIMIT ` + fmt.Sprintf("$%d", len(args))
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return zero, ErrProjectionReadbackSource
	}
	events := make([]BillingProjectionEvent, 0, len(ids))
	for rows.Next() {
		if len(events) >= len(ids) {
			rows.Close()
			return zero, ErrProjectionReadbackSource
		}
		var event BillingProjectionEvent
		if err := rows.Scan(&event.RequestID, &event.UserID, &event.TokenID, &event.Source,
			&event.ActualQuota, &event.SettledAt, &event.Version, &event.PayloadHash); err != nil {
			rows.Close()
			return zero, ErrProjectionReadbackSource
		}
		events = append(events, event)
	}
	readErr, closeErr = rows.Err(), rows.Close()
	if readErr != nil || closeErr != nil || ctx.Err() != nil {
		return zero, ErrProjectionReadbackSource
	}
	sample, err := validateOfflineBillingProjectionSource(binding.SinkID, r.target, ids, bound, events)
	if err != nil {
		return zero, ErrProjectionReadbackSource
	}
	// The namespace comes from the typed canonical target only AFTER its digest
	// matched the actually observed sink registration in this same snapshot.
	observed, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{
		Binding:    billingprojection.VerifyBinding{SinkID: bound.SinkID, Namespace: sample.target.Namespace(), DestinationHash: bound.DestinationHash},
		RequestIDs: sample.requestIDs,
	})
	if err != nil || tx.Commit() != nil || ctx.Err() != nil {
		return zero, ErrProjectionReadbackSource
	}
	return billingprojection.VerifyPGRead{Observed: observed, State: billingprojection.VerifyReadExhausted, Rows: sample.rows}, nil
}
