//go:build writer_fence_qa && scoped_chat_claim_pg_qa

package isolatedwriterfence

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Source template only; the isolated tagged harness owns preflight and DDL.
//
//go:embed scoped_chat_claim_fixture.sql
var scopedChatClaimFixtureSQL string

const fixtureChatClaim = `SELECT iwf_chat_api.mark_once(
 $1,$2::text::uuid,$3,$4,$5,$6,$7,$8,$9)::text`

type chatFixtureQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type freshChatFixtureHold struct {
	nonce, xid string
}

func scopedClaimExactRefusal(t *testing.T, err error, code, message string) {
	t.Helper()
	var wire *pgconn.PgError
	if !errors.As(err, &wire) || wire.Code != code || wire.Message != message {
		t.Fatalf("synthetic claim refusal did not match: SQLSTATE=%s", state(err))
	}
}

func scopedClaimMustRequirePassword(t *testing.T, ctx context.Context, cfg *pgx.ConnConfig) {
	t.Helper()
	wrong := cfg.Copy()
	wrong.Password = password(t)
	if wrong.Password == cfg.Password {
		t.Fatal("synthetic password probe duplicate")
	}
	unexpected, err := pgx.ConnectConfig(ctx, wrong)
	if unexpected != nil {
		// No command is ever sent through an unexpected authentication path.
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = unexpected.Close(stop)
	}
	if state(err) != "28P01" {
		t.Fatal("password-authenticated isolated role required; no trust/login bypass")
	}
}

func scopedFreshHoldInFixture(t *testing.T, ctx context.Context, c *pgx.Conn, request string) freshChatFixtureHold {
	t.Helper()
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal("open synthetic prehold transaction")
	}
	defer rollback(tx)
	scopedClaimDurability(t, ctx, tx)
	var h freshChatFixtureHold
	err = tx.QueryRow(ctx, "SELECT prehold_nonce::text,prehold_xid FROM iwf_chat_api.fresh_held($1,$2)", request, int64(4)).Scan(&h.nonce, &h.xid)
	if err != nil || h.nonce == "" || h.xid == "" {
		t.Fatalf("fresh synthetic held observation unavailable: SQLSTATE=%s", state(err))
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("synthetic prehold commit not acknowledged; quarantine: SQLSTATE=%s", state(err))
	}
	return h // Only the same original invocation owns this acknowledged fixture fact.
}

func scopedClaimQuery(ctx context.Context, q chatFixtureQuery, request string, h freshChatFixtureHold,
	revision int64, wire []byte) (string, error) {
	var claim string
	err := q.QueryRow(ctx, fixtureChatClaim, request, h.nonce, h.xid, revision,
		bytes.Repeat([]byte{1}, 32), wire, bytes.Repeat([]byte{3}, 32), int64(32), int64(3)).Scan(&claim)
	return claim, err
}

func scopedClaimReadback(t *testing.T, ctx context.Context, admin *pgx.Conn, request, wantState, wantClaim string) {
	t.Helper()
	var ownerState, diagnostic, seenClaim string
	var hasExactClaim bool
	var wallet, key int64
	err := admin.QueryRow(ctx, `SELECT o.state,o.diagnostic,o.held_from_wallet,o.held_from_key,
 COALESCE(c.claim_nonce::text,''),COALESCE(
 c.invocation_nonce=o.prehold_nonce AND c.prehold_xid=o.prehold_xid AND c.login_oid=o.prehold_login
 AND c.key_revision=o.key_revision AND c.attempt=1 AND c.channel_id=21 AND c.egress_epoch=3
 AND c.profile='synthetic-isolated-short' AND c.model_name='synthetic-model' AND c.use_group='synthetic-group'
 AND c.amount=o.amount AND c.cap=32 AND c.ingress_digest=decode(repeat('01',32),'hex')
 AND c.wire_digest=decode(repeat('02',32),'hex') AND c.tariff_digest=decode(repeat('03',32),'hex'),false)
 FROM iwf_chat_private.owners o LEFT JOIN iwf_chat_private.claims c USING(request_id)
 WHERE o.request_id=$1`, request).Scan(&ownerState, &diagnostic, &wallet, &key, &seenClaim, &hasExactClaim)
	if err != nil || ownerState != wantState || wallet != 100 || key != 100 {
		t.Fatalf("synthetic owner state/amount not confirmed: SQLSTATE=%s", state(err))
	}
	switch wantClaim {
	case "":
		if diagnostic != "" || seenClaim != "" || hasExactClaim {
			t.Fatal("unexpected persisted synthetic dispatch claim")
		}
	case "presence-only":
		if diagnostic != "scoped_dispatch_claimed" || seenClaim == "" || !hasExactClaim {
			t.Fatal("ambiguous app acknowledgement cannot be reconciled from exact synthetic marker")
		}
	default:
		if diagnostic != "scoped_dispatch_claimed" || seenClaim != wantClaim || !hasExactClaim {
			t.Fatal("synthetic owner/result evidence mismatch")
		}
	}
}

// Verify real server durability settings on the pinned connection/transaction
// that this fixture will use, not on an unrelated inspection connection.
func scopedClaimDurability(t *testing.T, ctx context.Context, q chatFixtureQuery) {
	t.Helper()
	var fsync, fullWrites, syncCommit string
	err := q.QueryRow(ctx, `SELECT pg_catalog.current_setting('fsync'),
 pg_catalog.current_setting('full_page_writes'), pg_catalog.current_setting('synchronous_commit')`).
		Scan(&fsync, &fullWrites, &syncCommit)
	if err != nil || fsync != "on" || fullWrites != "on" || syncCommit != "on" {
		t.Fatal("exact fixture fsync/full_page_writes/synchronous_commit must all be on")
	}
}

const scopedClaimObservePrivilege = `session_user=current_user AND EXISTS
 (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname=session_user AND rolsuper)`

type scopedClaimBackend struct {
	pid   int32
	start time.Time
}

func scopedClaimObserveBackend(t *testing.T, ctx context.Context, observer, target *pgx.Conn, login string) scopedClaimBackend {
	t.Helper()
	pid := int32(target.PgConn().PID())
	var b scopedClaimBackend
	err := observer.QueryRow(ctx, `SELECT pid,backend_start FROM pg_catalog.pg_stat_activity
 WHERE pid=$1 AND usename=$2 AND datname=current_database() AND backend_type='client backend'
 AND backend_start IS NOT NULL AND `+scopedClaimObservePrivilege, pid, login).Scan(&b.pid, &b.start)
	if err != nil || pid <= 0 || b.pid != pid || b.start.IsZero() {
		t.Fatal("exact isolated backend and observation privilege unavailable")
	}
	return b
}

// A positive observation, not elapsed time or a client deadline, establishes
// blocking/quiescence. Each poll uses a new read-only statement snapshot.
func scopedClaimObserveUntil(ctx context.Context, observer *pgx.Conn, query string, args ...any) error {
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		var allowed, proven bool
		if err := observer.QueryRow(ctx, query, args...).Scan(&allowed, &proven); err != nil {
			return err
		}
		if !allowed {
			return errors.New("isolated PG observation privilege unavailable")
		}
		if proven {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

const scopedClaimAwaitOwnerLock = `SELECT ` + scopedClaimObservePrivilege + `, EXISTS (
 SELECT 1 FROM pg_catalog.pg_stat_activity w
 JOIN pg_catalog.pg_stat_activity b ON b.pid=$3 AND b.backend_start=$4
 JOIN pg_catalog.pg_locks waiting ON waiting.pid=w.pid AND NOT waiting.granted
 JOIN pg_catalog.pg_locks held ON held.pid=b.pid AND held.granted
  AND held.locktype='transactionid' AND held.mode='ExclusiveLock' AND held.transactionid=b.backend_xid
 WHERE w.pid=$1 AND w.backend_start=$2 AND w.datname=current_database() AND b.datname=w.datname
  AND w.usename='iwf_chat_new' AND b.usename=session_user AND b.state='idle in transaction'
  AND w.state='active' AND w.wait_event_type='Lock' AND w.wait_event='transactionid'
  AND pg_catalog.strpos(w.query,'iwf_chat_api.mark_once')>0
  AND waiting.locktype='transactionid' AND waiting.mode='ShareLock' AND waiting.transactionid=held.transactionid
  AND pg_catalog.pg_blocking_pids(w.pid)=ARRAY[b.pid]
)`

const scopedClaimBackendGoneWhileBlocked = `SELECT ` + scopedClaimObservePrivilege + `,
 NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity WHERE pid=$1) AND
 NOT EXISTS (SELECT 1 FROM pg_catalog.pg_locks WHERE pid=$1) AND EXISTS (
  SELECT 1 FROM pg_catalog.pg_stat_activity b
  JOIN pg_catalog.pg_locks held ON held.pid=b.pid AND held.granted
   AND held.locktype='transactionid' AND held.mode='ExclusiveLock' AND held.transactionid=b.backend_xid
  WHERE b.pid=$2 AND b.backend_start=$3 AND b.datname=current_database()
   AND b.usename=session_user AND b.state='idle in transaction' AND b.backend_xid::text=$4
 )`

func scopedClaimCancellation(t *testing.T, ctx context.Context, adminCfg, newCfg *pgx.ConnConfig, wire []byte) {
	t.Helper()
	const request = "synthetic-canceled"
	// Do not register the shared test cleanup: pgx.Conn is not safe for Close
	// from the test goroutine while its query worker owns the connection.
	claimant, err := pgx.ConnectConfig(ctx, newCfg)
	if err != nil {
		t.Fatalf("synthetic claimant connection failed: SQLSTATE=%s", state(err))
	}
	claimantTransferred := false
	defer func() {
		if !claimantTransferred {
			closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = claimant.Close(closeCtx)
		}
	}()
	observer := connect(t, ctx, adminCfg)
	claimantBackend := scopedClaimObserveBackend(t, ctx, observer, claimant, newCfg.User)
	hold := scopedFreshHoldInFixture(t, ctx, claimant, request)

	// No blanket defer rolls the blocker back under an outstanding claimant.
	// If observation itself fails, quarantine the fixture and let the
	// server's preinstalled idle-transaction bound/capsule teardown end it.
	blocker, err := pgx.ConnectConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("synthetic blocker connection failed: SQLSTATE=%s", state(err))
	}
	releaseProven := true // There is no in-flight claim query until handoff below.
	defer func() {
		if releaseProven {
			closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = blocker.Close(closeCtx)
		}
	}()
	blockerBackend := scopedClaimObserveBackend(t, ctx, observer, blocker, adminCfg.User)
	blockerTx, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal("open synthetic owner blocker")
	}
	exec(t, ctx, blockerTx, "SET LOCAL idle_in_transaction_session_timeout='20s'; SET LOCAL lock_timeout='1s'")
	var lockedID string
	err = blockerTx.QueryRow(ctx, "SELECT request_id FROM iwf_chat_private.owners WHERE request_id=$1 FOR UPDATE", request).Scan(&lockedID)
	if err != nil || lockedID != request {
		t.Fatal("did not hold the exact synthetic owner row")
	}
	var blockerXID string
	err = observer.QueryRow(ctx, `SELECT backend_xid::text FROM pg_catalog.pg_stat_activity
 WHERE pid=$1 AND backend_start=$2 AND datname=current_database() AND state='idle in transaction'
 AND backend_xid IS NOT NULL AND `+scopedClaimObservePrivilege, blockerBackend.pid, blockerBackend.start).Scan(&blockerXID)
	if err != nil || blockerXID == "" {
		t.Fatal("cannot identify exact blocker transaction")
	}

	// There is intentionally no COMMIT anywhere for this claimant transaction.
	claimTx, err := claimant.Begin(ctx)
	if err != nil {
		t.Fatal("open explicit synthetic claimant transaction")
	}
	queryCtx, cancelQuery := context.WithTimeout(ctx, 8*time.Second)
	defer cancelQuery()
	result := make(chan error, 1)
	releaseProven = false
	// Permanently transfer ownership before starting the only concurrent
	// query. The worker also rolls back and closes its own connection in order.
	// With a buffered result, even a quarantined worker never needs the test
	// goroutine to receive before it can finish. No testing.T calls in worker.
	claimantTransferred = true
	go func(c *pgx.Conn, tx pgx.Tx) {
		_, queryErr := scopedClaimQuery(queryCtx, tx, request, hold, 4, wire)
		rollbackCtx, cancelRollback := context.WithTimeout(context.Background(), time.Second)
		_ = tx.Rollback(rollbackCtx) // A canceled driver may already have closed.
		cancelRollback()
		closeCtx, cancelClose := context.WithTimeout(context.Background(), time.Second)
		_ = c.Close(closeCtx)
		cancelClose()
		result <- queryErr
	}(claimant, claimTx)
	waitCtx, cancelWait := context.WithTimeout(ctx, 3*time.Second)
	waitErr := scopedClaimObserveUntil(waitCtx, observer, scopedClaimAwaitOwnerLock,
		claimantBackend.pid, claimantBackend.start, blockerBackend.pid, blockerBackend.start)
	cancelWait()
	cancelQuery()

	resultDeadline := time.NewTimer(3 * time.Second)
	defer resultDeadline.Stop()
	var queryErr error
	select {
	case queryErr = <-result:
	case <-resultDeadline.C:
		t.Fatal("claimant owner did not finish bounded teardown; blocker remains bounded and fixture quarantined")
	}
	proofCtx, cancelProof := context.WithTimeout(context.Background(), 3*time.Second)
	proofErr := scopedClaimObserveUntil(proofCtx, observer, scopedClaimBackendGoneWhileBlocked,
		claimantBackend.pid, blockerBackend.pid, blockerBackend.start, blockerXID)
	cancelProof()
	if proofErr != nil {
		t.Fatal("original claimant backend/locks not proven gone while blocker held; fixture quarantined")
	}
	releaseProven = true
	finalCtx, cancelFinal := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelFinal()
	if err = blockerTx.Rollback(finalCtx); err != nil {
		t.Fatal("confirmed claimant stopped, but blocker rollback acknowledgement unavailable")
	}
	scopedClaimReadback(t, finalCtx, observer, request, "held_v2", "")
	if waitErr != nil {
		t.Fatal("expected PostgreSQL row-lock wait was not observed before cancellation")
	}
	if ctx.Err() != nil || !(errors.Is(queryErr, context.Canceled) || state(queryErr) == "57014") {
		t.Fatalf("explicit cancellation outcome not confirmed: SQLSTATE=%s", state(queryErr))
	}
}

func TestIsolatedScopedChatClaimSingleMark(t *testing.T) {
	if os.Getenv("NEWAPI_SCOPED_CHAT_CLAIM_QA") != "1" {
		t.Skip("synthetic Chat claim fixture explicitly opt-in")
	}
	if os.Getenv("NEWAPI_SCOPED_CHAT_CLAIM_EXCLUSIVE_ACK") != "disposable-chat-claim-cluster-no-egress" {
		t.Fatal("separately owned disposable Chat-claim cluster and no-egress capsule required")
	}
	cfg, systemID := explicitConfig(t)
	if os.Getenv("NEWAPI_SCOPED_CHAT_CLAIM_SYSTEM_ID") != systemID {
		t.Fatal("independently recorded exact dedicated Chat-claim cluster needed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	scopedClaimMustRequirePassword(t, ctx, cfg)
	admin := connect(t, ctx, cfg)
	bootstrap, err := admin.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		t.Fatal("synthetic Chat-claim preflight transaction unavailable")
	}
	defer rollback(bootstrap)
	// This exact pinned transaction validates disposable identity/authority
	// before any role, schema, database ACL, or other fixture DDL can execute.
	preDDL(t, ctx, bootstrap, cfg, systemID)
	scopedClaimDurability(t, ctx, bootstrap)
	exec(t, ctx, bootstrap, "SET LOCAL debug_print_parse=off; SET LOCAL debug_print_rewritten=off; SET LOCAL debug_print_plan=off; SET LOCAL log_statement='none'; SET LOCAL log_min_error_statement='panic'; SET LOCAL log_min_duration_statement='-1'; SET LOCAL log_min_duration_sample='-1'; SET LOCAL log_transaction_sample_rate=0; SET LOCAL log_parameter_max_length=0; SET LOCAL log_parameter_max_length_on_error=0")
	newPass, oldPass := password(t), password(t)
	exec(t, ctx, bootstrap, strings.NewReplacer(
		"__CHAT_NEW_PASSWORD__", "'"+newPass+"'", "__CHAT_OLD_PASSWORD__", "'"+oldPass+"'",
	).Replace(scopedChatClaimFixtureSQL))
	database := pgx.Identifier{cfg.Database}.Sanitize()
	exec(t, ctx, bootstrap, "REVOKE ALL ON DATABASE "+database+" FROM PUBLIC; GRANT CONNECT ON DATABASE "+database+" TO iwf_chat_new,iwf_chat_old")
	scopedClaimDurability(t, ctx, bootstrap)
	if err := bootstrap.Commit(ctx); err != nil {
		t.Fatalf("synthetic installation acknowledgement uncertain; quarantine: SQLSTATE=%s", state(err))
	}

	newCfg, oldCfg := cfg.Copy(), cfg.Copy()
	newCfg.User, newCfg.Password = "iwf_chat_new", newPass
	oldCfg.User, oldCfg.Password = "iwf_chat_old", oldPass
	scopedClaimMustRequirePassword(t, ctx, newCfg)
	scopedClaimMustRequirePassword(t, ctx, oldCfg)
	current := connect(t, ctx, newCfg)
	old := connect(t, ctx, oldCfg)
	scopedClaimDurability(t, ctx, current)
	scopedClaimDurability(t, ctx, old)
	wire := bytes.Repeat([]byte{2}, 32)
	const claimed = "synthetic-first"
	h := scopedFreshHoldInFixture(t, ctx, current, claimed)

	// Wrong authenticated original principal cannot use SET ROLE to obtain
	// the definer operation. Bootstrap can set role; session_user cannot change.
	exec(t, ctx, admin, "SET ROLE iwf_chat_new")
	_, err = scopedClaimQuery(ctx, admin, claimed, h, 4, wire)
	scopedClaimExactRefusal(t, err, "42501", "synthetic_chat_principal_denied")
	exec(t, ctx, admin, "RESET ROLE")
	deny(t, ctx, old, "SELECT iwf_chat_api.fresh_held('synthetic-old-denied',4)", "42501")
	deny(t, ctx, current, "SELECT * FROM iwf_chat_private.claims", "42501")
	deny(t, ctx, current, "SET ROLE iwf_chat_owner", "42501")
	deny(t, ctx, old, "SET SESSION AUTHORIZATION iwf_chat_new", "42501")

	// Unknown provenance, saved ordinary held owner, changed digest, and a
	// second backend with the same principal all refuse without a mark.
	_, err = scopedClaimQuery(ctx, current, "synthetic-historical", h, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
	_, err = scopedClaimQuery(ctx, current, claimed, h, 4, []byte{2})
	scopedClaimExactRefusal(t, err, "22023", "synthetic_chat_input_denied")
	_, err = scopedClaimQuery(ctx, current, claimed, h, 4, bytes.Repeat([]byte{9}, 32))
	scopedClaimExactRefusal(t, err, "22023", "synthetic_chat_input_denied")
	other := connect(t, ctx, newCfg)
	_, err = scopedClaimQuery(ctx, other, claimed, h, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
	var duplicateHold string
	err = current.QueryRow(ctx, "SELECT prehold_nonce::text FROM iwf_chat_api.fresh_held($1,$2)", claimed, int64(4)).Scan(&duplicateHold)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_fresh")
	scopedClaimReadback(t, ctx, admin, claimed, "held_v2", "")
	_, err = scopedClaimQuery(ctx, current, "synthetic-missing", h, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
	var missing int64
	err = admin.QueryRow(ctx, "SELECT count(*) FROM iwf_chat_private.owners WHERE request_id='synthetic-missing'").Scan(&missing)
	if err != nil || missing != 0 {
		t.Fatal("absent owner was unexpectedly inserted")
	}

	const beforeCommit = "synthetic-before-prehold-commit"
	sameTx, err := current.Begin(ctx)
	if err != nil {
		t.Fatal("open same-transaction negative fixture")
	}
	defer rollback(sameTx)
	var premature freshChatFixtureHold
	err = sameTx.QueryRow(ctx, "SELECT prehold_nonce::text,prehold_xid FROM iwf_chat_api.fresh_held($1,$2)", beforeCommit, int64(4)).Scan(&premature.nonce, &premature.xid)
	if err != nil {
		t.Fatalf("prepare uncommitted synthetic hold: SQLSTATE=%s", state(err))
	}
	_, err = scopedClaimQuery(ctx, sameTx, beforeCommit, premature, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
	if err := sameTx.Rollback(ctx); err != nil {
		t.Fatalf("uncommitted prehold fixture rollback unconfirmed: SQLSTATE=%s", state(err))
	}
	err = admin.QueryRow(ctx, "SELECT count(*) FROM iwf_chat_private.owners WHERE request_id=$1", beforeCommit).Scan(&missing)
	if err != nil || missing != 0 {
		t.Fatal("uncommitted hold or mark survived")
	}

	freshTx, err := current.Begin(ctx)
	if err != nil {
		t.Fatal("open synthetic mark transaction")
	}
	defer rollback(freshTx)
	claim, err := scopedClaimQuery(ctx, freshTx, claimed, h, 4, wire)
	if err != nil || claim == "" {
		t.Fatalf("fresh synthetic marker not prepared: SQLSTATE=%s", state(err))
	}
	exec(t, ctx, old, "SET lock_timeout='100ms'; SET statement_timeout='2s'")
	deny(t, ctx, old, "SELECT iwf_chat_api.old_admit('synthetic-first','refund')", "55P03")
	scopedClaimDurability(t, ctx, freshTx)
	if err := freshTx.Commit(ctx); err != nil {
		t.Fatalf("synthetic mark commit not acknowledged; quarantine: SQLSTATE=%s", state(err))
	}
	scopedClaimReadback(t, ctx, admin, claimed, "delivery_unknown_v2", claim)
	for _, kind := range []string{"refund", "settlement"} {
		_, err = old.Exec(ctx, "SELECT iwf_chat_api.old_admit($1,$2)", claimed, kind)
		scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_old_owner_denied")
	}
	_, err = scopedClaimQuery(ctx, current, claimed, h, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
	scopedClaimReadback(t, ctx, admin, claimed, "delivery_unknown_v2", claim)

	// The exact existing old held predicates may win before the scoped
	// claim. The scoped function never overwrites them or emits a live permit.
	for _, tc := range []struct{ request, kind, state string }{
		{"synthetic-old-refund", "refund", "refund_ready_v2"},
		{"synthetic-old-settlement", "settlement", "settlement_review_v2"},
	} {
		hold := scopedFreshHoldInFixture(t, ctx, current, tc.request)
		if _, err := old.Exec(ctx, "SELECT iwf_chat_api.old_admit($1,$2)", tc.request, tc.kind); err != nil {
			t.Fatalf("old synthetic predicate should win first: SQLSTATE=%s", state(err))
		}
		_, err := scopedClaimQuery(ctx, current, tc.request, hold, 4, wire)
		scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")
		scopedClaimReadback(t, ctx, admin, tc.request, tc.state, "")
	}

	const rolled = "synthetic-rollback"
	rh := scopedFreshHoldInFixture(t, ctx, current, rolled)
	rolledTx, err := current.Begin(ctx)
	if err != nil {
		t.Fatal("open known rollback transaction")
	}
	defer rollback(rolledTx)
	if _, err := scopedClaimQuery(ctx, rolledTx, rolled, rh, 4, wire); err != nil {
		t.Fatalf("proposed mark unavailable before known rollback: SQLSTATE=%s", state(err))
	}
	if err := rolledTx.Rollback(ctx); err != nil {
		t.Fatalf("rollback acknowledgement uncertain: SQLSTATE=%s", state(err))
	}
	scopedClaimReadback(t, ctx, admin, rolled, "held_v2", "")

	const loss = "synthetic-suppressed-ack"
	lh := scopedFreshHoldInFixture(t, ctx, current, loss)
	committed, err := current.Begin(ctx)
	if err != nil {
		t.Fatal("open synthetic lost-observation transaction")
	}
	defer rollback(committed)
	if _, err := scopedClaimQuery(ctx, committed, loss, lh, 4, wire); err != nil {
		t.Fatalf("open synthetic mark unavailable: SQLSTATE=%s", state(err))
	}
	scopedClaimDurability(t, ctx, committed)
	if err := committed.Commit(ctx); err != nil {
		t.Fatalf("test driver did not see expected COMMIT: SQLSTATE=%s", state(err))
	}
	// Model lost observation by discarding the committed nonce; no claim
	// is minted at readback. This is not network-level ACK loss injection.
	scopedClaimReadback(t, ctx, admin, loss, "delivery_unknown_v2", "presence-only")
	_, err = scopedClaimQuery(ctx, current, loss, lh, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_hold_not_eligible")

	scopedClaimCancellation(t, ctx, cfg, newCfg, wire)

	const stale = "synthetic-stale-revision"
	sh := scopedFreshHoldInFixture(t, ctx, current, stale)
	exec(t, ctx, admin, "UPDATE iwf_chat_private.keys SET revision=5 WHERE key_id=17 AND revision=4")
	_, err = scopedClaimQuery(ctx, current, stale, sh, 4, wire)
	scopedClaimExactRefusal(t, err, "55000", "synthetic_chat_key_stale")
	scopedClaimReadback(t, ctx, admin, stale, "held_v2", "")

	// Leave synthetic evidence to the separately authorized cluster lifecycle.
	// No scoped terminal, refund, transport, provider call, or cleanup exists.
}
