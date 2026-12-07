//go:build scoped_chat_original_pg_qa

package billingrecovery

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/QuantumNous/new-api/model"
)

const (
	scopedExternalInitialQuota = 1000
	scopedExternalHeldQuota    = 100
	scopedExternalActualQuota  = 36
	scopedExternalPromptTokens = 47
	scopedExternalOutputTokens = 12
)

var scopedExternalWireDigest = func() string {
	hash := sha256.Sum256([]byte(scopedchatmockqa.Wire))
	return hex.EncodeToString(hash[:])
}()

type scopedExternalSnapshot struct {
	PID                                                                    int
	OwnerState, DispatchState, Source, LastErrorCode                       string
	FingerprintMatches, RecoveryReady, SameWire, SuccessfulObservation     bool
	NextRetryAt, Attempts, LogRetryAt                                      int64
	Actual, DispatchQuota, HeldSource, HeldKey, PreConsumed, OwnerPaid     int64
	OwnerBonus, OwnerReward, PromptTokens, OutputTokens, TotalTokens       int64
	Wallet, Paid, Bonus, Reward, KeyRemaining, KeyUsed                     int64
	UserUsed, UserRequests, ChannelUsed                                    int64
	Owners, Dispatches, LedgerRows, Operations, DebitRows, CreditRows, Net int64
}

// The observer is a different physical session pinned from the already
// qualified two-connection runtime pool. It is not a second installer or an
// independently least-privilege PostgreSQL login. Do not call the writer
// FOR SHARE definer inside this READ ONLY transaction. The writer keeps its
// original separate system/generation/role checks.
func readScopedExternalSnapshot(t *testing.T, ctx context.Context, conn *sql.Conn, id, fingerprint string, userID, keyID int) scopedExternalSnapshot {
	t.Helper()
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := conn.BeginTx(readCtx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal("could not begin independent read-only original accounting snapshot")
	}
	defer tx.Rollback()
	var s scopedExternalSnapshot
	var scoped bool
	if err := tx.QueryRowContext(readCtx, `SELECT pg_catalog.pg_backend_pid(),
		current_user=session_user AND session_user='newapi_scoped_original_runtime'
		AND d.datname='newapi_scoped_original_qa' AND d.oid::pg_catalog.text=$1
		AND r.oid::pg_catalog.text=$2 AND r.rolcanlogin AND NOT r.rolsuper
		AND NOT r.rolcreatedb AND NOT r.rolcreaterole AND NOT r.rolreplication AND NOT r.rolbypassrls
		AND pg_catalog.current_schemas(true)=ARRAY['pg_catalog','public']::pg_catalog.name[]
		AND pg_catalog.inet_server_addr()='127.0.0.1'::pg_catalog.inet
		AND pg_catalog.current_setting('server_version_num')='180006'
		AND pg_catalog.current_setting('transaction_read_only')='on'
		AND pg_catalog.current_setting('transaction_isolation')='repeatable read'
		AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_stat_activity
		     WHERE datname=d.datname AND backend_type='client backend'
		     AND pid<>pg_catalog.pg_backend_pid() AND usename=session_user)=1
		AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_stat_activity
		     WHERE datname=d.datname AND backend_type='client backend')=2
		FROM pg_catalog.pg_database d CROSS JOIN pg_catalog.pg_roles r
		WHERE d.datname=pg_catalog.current_database() AND r.rolname=session_user`,
		os.Getenv("TEST_SCOPED_CHAT_PG_DATABASE_OID"), os.Getenv("TEST_SCOPED_CHAT_PG_LOGIN_OID")).Scan(&s.PID, &scoped); err != nil || !scoped || s.PID <= 0 {
		t.Fatal("readback was not on the expected pinned runtime role, database and snapshot")
	}

	err = tx.QueryRowContext(readCtx, `SELECT
		coalesce(f.state,''),coalesce(j.state,''),coalesce(f.source,''),coalesce(f.last_error_code,''),
		coalesce(f.token_fingerprint=$5,false),
		coalesce(f.settlement_recovery<>'' AND f.settlement_recovery::jsonb=
		  pg_catalog.jsonb_build_object('version',1,'account_order',pg_catalog.jsonb_build_array('paid'::text),'channel_id',$4::integer,'log_expected',false),false),
		coalesce(j.outbound_digest=$8,false),
		coalesce(j.response_digest ~ '^[0-9a-f]{64}$' AND j.review_reason='' AND j.rounded_quota='36',false),
		coalesce(f.next_retry_at,0),coalesce(f.attempts,0),coalesce(f.settlement_log_retry_at,0),
		coalesce(f.actual_quota,0),coalesce(j.actual_quota,0),coalesce(f.source_held,0),coalesce(f.token_held,0),
		coalesce(f.pre_consumed,0),coalesce(f.paid,0),coalesce(f.bonus,0),coalesce(f.reward,0),
		coalesce(j.prompt_tokens,0),coalesce(j.completion_tokens,0),coalesce(j.total_tokens,0),
		u.quota,u.quota_paid,u.quota_bonus,u.quota_reward,k.remain_quota,k.used_quota,
		u.used_quota,u.request_count,c.used_quota,
		(SELECT count(*) FROM public.billing_finalizations),
		(SELECT count(*) FROM public.scoped_chat_dispatches_v1),
		(SELECT count(*) FROM public.balance_ledger),
		(SELECT count(*) FROM public.balance_ledger_operations),
		(SELECT count(*) FROM public.balance_ledger l JOIN public.balance_ledger_operations o
		    ON o.id=l.operation_id AND o.user_id=l.user_id AND o.idempotency_key=l.idempotency_key
		  WHERE l.request_id=$1 AND l.user_id=$2 AND l.account='paid' AND l.delta=-100 AND l.reason=$6
		    AND l.reference_type='relay' AND l.reference_id=$1 AND o.operation='debit'
		    AND l.idempotency_key='billing:preconsume:' || $1
		    AND o.total_before=1000 AND o.total_after=900
		    AND l.balance_before=1000 AND l.balance_after=900 AND l.total_before=1000 AND l.total_after=900),
		(SELECT count(*) FROM public.balance_ledger l JOIN public.balance_ledger_operations o
		    ON o.id=l.operation_id AND o.user_id=l.user_id AND o.idempotency_key=l.idempotency_key
		  WHERE l.request_id=$1 AND l.user_id=$2 AND l.account='paid' AND l.delta=64 AND l.reason=$7
		    AND l.reference_type='relay' AND l.reference_id=$1 AND o.operation='credit'
		    AND l.idempotency_key='billing:settle_refund:' || $1 || ':64'
		    AND o.total_before=900 AND o.total_after=964
		    AND l.balance_before=900 AND l.balance_after=964 AND l.total_before=900 AND l.total_after=964),
		(SELECT coalesce(sum(l.delta),0) FROM public.balance_ledger l WHERE l.request_id=$1 AND l.user_id=$2)
		FROM public.users u JOIN public.tokens k ON k.user_id=u.id AND k.id=$3
		JOIN public.channels c ON c.id=$4
		LEFT JOIN public.billing_finalizations f ON f.request_id=$1 AND f.user_id=u.id AND f.token_id=k.id
		LEFT JOIN public.scoped_chat_dispatches_v1 j ON j.request_id=f.request_id
		WHERE u.id=$2 AND u.deleted_at IS NULL AND k.deleted_at IS NULL`, id, userID, keyID, scopedchatmockqa.Channel, fingerprint,
		model.LedgerReasonBillingPreConsume, model.LedgerReasonBillingSettle, scopedExternalWireDigest).
		Scan(&s.OwnerState, &s.DispatchState, &s.Source, &s.LastErrorCode,
			&s.FingerprintMatches, &s.RecoveryReady, &s.SameWire, &s.SuccessfulObservation,
			&s.NextRetryAt, &s.Attempts, &s.LogRetryAt,
			&s.Actual, &s.DispatchQuota, &s.HeldSource, &s.HeldKey, &s.PreConsumed, &s.OwnerPaid, &s.OwnerBonus, &s.OwnerReward,
			&s.PromptTokens, &s.OutputTokens, &s.TotalTokens,
			&s.Wallet, &s.Paid, &s.Bonus, &s.Reward, &s.KeyRemaining, &s.KeyUsed, &s.UserUsed, &s.UserRequests, &s.ChannelUsed,
			&s.Owners, &s.Dispatches, &s.LedgerRows, &s.Operations, &s.DebitRows, &s.CreditRows, &s.Net)
	if err != nil {
		t.Fatal("independent original request/ledger readback did not produce an exact row")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal("independent read-only accounting snapshot did not close cleanly")
	}
	return s
}

func (s scopedExternalSnapshot) isInitial() bool {
	return s == (scopedExternalSnapshot{PID: s.PID, Wallet: scopedExternalInitialQuota, Paid: scopedExternalInitialQuota, KeyRemaining: scopedExternalInitialQuota})
}

func (s scopedExternalSnapshot) isPending() bool {
	return s.NextRetryAt > 0 && s == (scopedExternalSnapshot{
		PID: s.PID, OwnerState: model.BillingSettlementReview, DispatchState: "observed", Source: "wallet", LastErrorCode: "settlement_unconfirmed",
		FingerprintMatches: true, RecoveryReady: true, SameWire: true, SuccessfulObservation: true, NextRetryAt: s.NextRetryAt,
		Actual: scopedExternalActualQuota, DispatchQuota: scopedExternalActualQuota,
		HeldSource: scopedExternalHeldQuota, HeldKey: scopedExternalHeldQuota, PreConsumed: scopedExternalHeldQuota, OwnerPaid: scopedExternalHeldQuota,
		PromptTokens: scopedExternalPromptTokens, OutputTokens: scopedExternalOutputTokens, TotalTokens: scopedExternalPromptTokens + scopedExternalOutputTokens,
		Wallet: scopedExternalInitialQuota - scopedExternalHeldQuota, Paid: scopedExternalInitialQuota - scopedExternalHeldQuota,
		KeyRemaining: scopedExternalInitialQuota - scopedExternalHeldQuota, KeyUsed: scopedExternalHeldQuota,
		Owners: 1, Dispatches: 1, LedgerRows: 1, Operations: 1, DebitRows: 1, Net: -scopedExternalHeldQuota,
	})
}

func (s scopedExternalSnapshot) isSettledFrom(pending scopedExternalSnapshot) bool {
	expected := pending
	expected.OwnerState, expected.LastErrorCode, expected.NextRetryAt = model.BillingSettled, "", 0
	expected.Wallet, expected.Paid, expected.KeyRemaining = scopedExternalInitialQuota-scopedExternalActualQuota, scopedExternalInitialQuota-scopedExternalActualQuota, scopedExternalInitialQuota-scopedExternalActualQuota
	expected.KeyUsed, expected.UserUsed, expected.UserRequests, expected.ChannelUsed = scopedExternalActualQuota, scopedExternalActualQuota, 1, scopedExternalActualQuota
	expected.LedgerRows, expected.Operations, expected.CreditRows, expected.Net = 2, 2, 1, -scopedExternalActualQuota
	return s == expected
}
