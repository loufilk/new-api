package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Faults execute inside PostgreSQL, including for Raw CTEs. The original
// financial triggers, foreign keys and deferred checks remain enabled.
type fundedOwnerSQLFault struct {
	table, timing, event string
	match, action        string
	deferred             bool
}

func installFundedOwnerSQLFault(t *testing.T, f *fundedLaneRuntimePGFixture, id string, fault fundedOwnerSQLFault) func() {
	t.Helper()
	require.True(t, billingLaneV1ID.MatchString(id))
	require.Contains(t, []string{"billing_finalizations", "billing_lane_grants_v1", "billing_lane_usage_evidence_v1",
		"billing_lane_settlement_events_v1", "billing_projection_events", "billing_lane_projection_pending_v1", "billing_lane_log_pending_v1"}, fault.table)
	require.Contains(t, []string{"BEFORE", "AFTER"}, fault.timing)
	require.Contains(t, []string{"INSERT", "UPDATE"}, fault.event)
	kind, deferral := "", ""
	if fault.deferred {
		require.Equal(t, "AFTER", fault.timing)
		kind, deferral = "CONSTRAINT ", "DEFERRABLE INITIALLY DEFERRED "
	}
	const name = "funded_owner_write_cte_fault"
	query := fmt.Sprintf(`CREATE FUNCTION public.%s() RETURNS trigger LANGUAGE plpgsql
 SET search_path TO pg_catalog AS $fault$
 BEGIN
  IF %s THEN %s END IF;
  RETURN NEW;
 END $fault$;
 CREATE %sTRIGGER %s %s %s ON public.%s
 %sFOR EACH ROW EXECUTE FUNCTION public.%s('%s')`,
		name, fault.match, fault.action, kind, name, fault.timing, fault.event, fault.table, deferral, name, id)
	require.NoError(t, f.admin.Exec(query).Error)
	var once sync.Once
	remove := func() {
		once.Do(func() {
			require.NoError(t, f.admin.Exec(fmt.Sprintf("DROP TRIGGER %s ON public.%s; DROP FUNCTION public.%s()", name, fault.table, name)).Error)
		})
	}
	t.Cleanup(remove)
	return remove
}

func TestFundedLaneRuntimeSettleWriteCTEPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, _ := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("write-cte-settle")
	_, err := f.r.FundGrant(t.Context(), grant, "write-cte-settle-fund", 1000, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)

	for _, tc := range []struct {
		name, table, match string
		want               error
		wantText           string
	}{
		{"grant_cas_zero", "billing_lane_grants_v1", "NEW.lane_id=TG_ARGV[0]", errBillingLaneV1Plan, ""},
		{"owner_cas_zero", "billing_finalizations", "NEW.request_id=TG_ARGV[0] AND NEW.state='lane_settled_v1'", errBillingLaneV1Plan, ""},
		{"outbox_zero", "billing_projection_events", "NEW.request_id=TG_ARGV[0]", errBillingLaneV1Owner, ""},
		{"stats_zero", "billing_lane_projection_pending_v1", "NEW.request_id=TG_ARGV[0]", errBillingLaneV1Plan, ""},
		{"log_zero", "billing_lane_log_pending_v1", "NEW.request_id=TG_ARGV[0]", nil, "funded lane display job already exists before fresh settlement"},
	} {
		t.Run(tc.name+"_rolls_back_every_write", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-"+tc.name, "settle")
			before := fundedOwnerFinancialSnapshot(t, f, p)
			event, id := "INSERT", p.ref.RequestID
			if tc.table == "billing_finalizations" || tc.table == "billing_lane_grants_v1" {
				event = "UPDATE"
			}
			if tc.table == "billing_lane_grants_v1" {
				id = grant.LaneID
			}
			remove := installFundedOwnerSQLFault(t, f, id, fundedOwnerSQLFault{
				table: tc.table, timing: "BEFORE", event: event, match: tc.match, action: "RETURN NULL;"})
			receipt, callErr := r.Settle(t.Context(), p.ref)
			if tc.want != nil {
				require.ErrorIs(t, callErr, tc.want, "zero rows must be detected before the deferred COMMIT checks")
			} else {
				require.ErrorContains(t, callErr, tc.wantText)
			}
			assert.Equal(t, PaidLaneV1Receipt{}, receipt)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			remove()
			settled, err := r.Settle(t.Context(), p.ref)
			require.NoError(t, err)
			assert.True(t, settled.Committed)
			assert.False(t, settled.Replayed)
			assert.Equal(t, 15, settled.Actual)
		})
	}

	for _, table := range []string{"billing_projection_events", "billing_lane_log_pending_v1"} {
		t.Run(table+"_conflict_preserves_original_row_and_rolls_back", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-conflict-"+table, "settle")
			now := time.Now().Unix()
			if table == "billing_projection_events" {
				event := BillingProjectionEvent{RequestID: p.ref.RequestID, UserID: p.ref.UserID, TokenID: p.ref.TokenID,
					Source: billingLaneV1Source, ActualQuota: 15, SettledAt: now, Version: 1, CreatedAt: now}
				event.PayloadHash = billingProjectionHash(event)
				require.NoError(t, f.admin.Create(&event).Error)
			} else {
				require.NoError(t, f.admin.Exec(`INSERT INTO public.billing_lane_log_pending_v1
 (request_id,next_retry_at,attempts,last_error_code,created_at,updated_at) VALUES(?,0,3,'log_missing',?,?)`, p.ref.RequestID, now, now).Error)
			}
			before := fundedOwnerFinancialSnapshot(t, f, p)
			receipt, callErr := r.Settle(t.Context(), p.ref)
			if table == "billing_projection_events" {
				require.ErrorIs(t, callErr, errBillingLaneV1Owner)
			} else {
				require.ErrorContains(t, callErr, "funded lane display job already exists before fresh settlement")
			}
			assert.Equal(t, PaidLaneV1Receipt{}, receipt)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			removed := f.admin.Exec("DELETE FROM public."+table+" WHERE request_id=?", p.ref.RequestID)
			require.NoError(t, removed.Error)
			require.EqualValues(t, 1, removed.RowsAffected)
			_, err := r.Settle(t.Context(), p.ref)
			require.NoError(t, err)
		})
	}

	t.Run("stats_unique_conflict_after_real_event_insert_rolls_back", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-stats-conflict", "settle")
		before := fundedOwnerFinancialSnapshot(t, f, p)
		// The real event INSERT satisfies the queue FK. This fixture inserts
		// the conflicting queue row in that same transaction, with every
		// production constraint still enabled.
		remove := installFundedOwnerSQLFault(t, f, p.ref.RequestID, fundedOwnerSQLFault{
			table: "billing_lane_settlement_events_v1", timing: "AFTER", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]",
			action: "INSERT INTO public.billing_lane_projection_pending_v1(request_id) VALUES(NEW.request_id);"})
		receipt, callErr := r.Settle(t.Context(), p.ref)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, callErr, &pgErr)
		assert.Equal(t, "23505", pgErr.Code)
		assert.Equal(t, "billing_lane_projection_pending_v1", pgErr.TableName)
		assert.Equal(t, PaidLaneV1Receipt{}, receipt)
		assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
		remove()
		_, err := r.Settle(t.Context(), p.ref)
		require.NoError(t, err)
	})

	t.Run("error_after_last_log_insert_rolls_back_original_event_and_grant", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-last-error", "settle")
		before := fundedOwnerFinancialSnapshot(t, f, p)
		remove := installFundedOwnerSQLFault(t, f, p.ref.RequestID, fundedOwnerSQLFault{
			table: "billing_lane_log_pending_v1", timing: "AFTER", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]",
			action: "RAISE EXCEPTION 'write CTE last row failure' USING ERRCODE='P0001';"})
		receipt, callErr := r.Settle(t.Context(), p.ref)
		require.ErrorContains(t, callErr, "write CTE last row failure")
		assert.Equal(t, PaidLaneV1Receipt{}, receipt)
		assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
		remove()
		_, err := r.Settle(t.Context(), p.ref)
		require.NoError(t, err)
	})
}

func TestFundedLaneRuntimeObserveWriteCTEPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("write-cte-observe")
	_, err := f.r.FundGrant(t.Context(), grant, "write-cte-observe-fund", 1000, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		fault fundedOwnerSQLFault
		code  string
	}{
		{"evidence_zero", fundedOwnerSQLFault{table: "billing_lane_usage_evidence_v1", timing: "BEFORE", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]", action: "RETURN NULL;"}, ""},
		{"owner_cas_zero", fundedOwnerSQLFault{table: "billing_finalizations", timing: "BEFORE", event: "UPDATE", match: "NEW.request_id=TG_ARGV[0] AND NEW.state='lane_observed_v1'", action: "RETURN NULL;"}, ""},
		{"evidence_check_rejects", fundedOwnerSQLFault{table: "billing_lane_usage_evidence_v1", timing: "BEFORE", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]", action: "NEW.total_tokens:=0;"}, "23514"},
		{"owner_after_write_rejects", fundedOwnerSQLFault{table: "billing_finalizations", timing: "AFTER", event: "UPDATE", match: "NEW.request_id=TG_ARGV[0] AND NEW.state='lane_observed_v1'", action: "RAISE EXCEPTION 'write CTE observe owner failure' USING ERRCODE='P0001';"}, "P0001"},
		{"evidence_deferred_commit_rejects", fundedOwnerSQLFault{table: "billing_lane_usage_evidence_v1", timing: "AFTER", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]", action: "RAISE EXCEPTION 'write CTE observe deferred failure' USING ERRCODE='P0001';", deferred: true}, "P0001"},
	} {
		t.Run(tc.name+"_retains_original_dispatched_hold", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-observe-"+tc.name, "observe")
			before := fundedOwnerFinancialSnapshot(t, f, p)
			remove := installFundedOwnerSQLFault(t, f, p.ref.RequestID, tc.fault)
			_, _, commits := observer.snapshot()
			receipt, echo, callErr := r.Observe(t.Context(), p.ref, p.proof)
			if tc.code == "" {
				require.ErrorIs(t, callErr, errBillingLaneV1Plan)
			} else {
				var pgErr *pgconn.PgError
				require.ErrorAs(t, callErr, &pgErr)
				assert.Equal(t, tc.code, pgErr.Code)
			}
			_, _, afterCommits := observer.snapshot()
			wantCommits := 0
			if tc.fault.deferred {
				wantCommits = 1
			}
			assert.Equal(t, wantCommits, afterCommits-commits)
			assert.Equal(t, PaidLaneV1Receipt{}, receipt)
			assert.Equal(t, PaidLaneV1TerminalUsageProof{}, echo)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			remove()
			_, _, err := r.Observe(t.Context(), p.ref, p.proof)
			require.NoError(t, err)
			_, err = r.Settle(t.Context(), p.ref)
			require.NoError(t, err)
		})
	}

	for _, state := range []string{"observed", "settled", "unknown", "review"} {
		t.Run(state+"_original_proof_replay_and_conflicting_proof", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-proof-"+state, "observe")
			if state == "unknown" {
				changed := f.admin.Table("public.billing_finalizations").Where("request_id=? AND state='lane_dispatched_v1'", p.ref.RequestID).Update("state", "lane_unknown_v1")
				require.NoError(t, changed.Error)
				require.EqualValues(t, 1, changed.RowsAffected)
			}
			if state == "observed" || state == "review" {
				p.proof.NativeStream = false
			}
			if state == "review" {
				p.proof.PromptTokens, p.proof.CompletionTokens, p.proof.TotalTokens = 41, 0, 41
			}
			receipt, echo, err := r.Observe(t.Context(), p.ref, p.proof)
			require.NoError(t, err)
			assert.True(t, receipt.Committed)
			assert.False(t, receipt.Replayed)
			assert.Equal(t, p.proof, echo)
			if state == "settled" {
				receipt, err = r.Settle(t.Context(), p.ref)
				require.NoError(t, err)
			}
			before := fundedOwnerFinancialSnapshot(t, f, p)
			replayed, repeatedProof, err := r.Observe(t.Context(), p.ref, p.proof)
			require.NoError(t, err)
			assert.True(t, replayed.Committed)
			assert.True(t, replayed.Replayed)
			assert.Equal(t, receipt.State, replayed.State)
			assert.Equal(t, p.proof, repeatedProof)
			conflicting := p.proof
			conflicting.TerminalResponseDigest = sha256.Sum256([]byte("different terminal response for original request"))
			rejected, rejectedProof, err := r.Observe(t.Context(), p.ref, conflicting)
			require.ErrorIs(t, err, errBillingLaneV1Owner)
			assert.Equal(t, PaidLaneV1Receipt{}, rejected)
			assert.Equal(t, PaidLaneV1TerminalUsageProof{}, rejectedProof)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			if state == "review" {
				assert.Equal(t, "lane_review_v1", receipt.State)
				assert.Equal(t, 41, receipt.Actual)
				_, err = r.Settle(t.Context(), p.ref)
				require.Error(t, err)
				_, err = r.CancelBeforeDispatch(t.Context(), p.ref)
				require.Error(t, err)
				assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			} else if state != "settled" {
				_, err = r.Settle(t.Context(), p.ref)
				require.NoError(t, err)
			}
		})
	}
}

func TestFundedLaneRuntimeWriteCTEPreparedRollbackPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, _ := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("write-cte-prepared")
	_, err := f.r.FundGrant(t.Context(), grant, "write-cte-prepared-fund", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	for _, stage := range []string{"observe", "settle"} {
		t.Run(stage+"_later_callback_error_rolls_back_successful_statement", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "write-cte-prepared-"+stage, stage)
			before := fundedOwnerFinancialSnapshot(t, f, p)
			failure := errors.New("failure after prepared write CTE")
			var prepared PaidLaneV1Receipt
			callErr := r.main.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				cap, err := r.store.ownerMutationCapability(tx)
				if err != nil {
					return err
				}
				if stage == "observe" {
					prepared, err = observeBillingLaneV1TerminalUsageTx(tx, cap, p.ref, billingLaneV1TerminalUsageProof(p.proof))
				} else {
					prepared, err = settleBillingLaneV1ObservedTx(tx, cap, p.ref)
				}
				if err != nil {
					return err
				}
				return failure
			})
			require.ErrorIs(t, callErr, failure)
			assert.False(t, prepared.Committed)
			assert.Equal(t, p.ref, prepared.Owner)
			assert.Equal(t, map[string]string{"observe": "lane_observed_v1", "settle": "lane_settled_v1"}[stage], prepared.State)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			if stage == "observe" {
				_, _, err := r.Observe(t.Context(), p.ref, p.proof)
				require.NoError(t, err)
			}
			_, err := r.Settle(t.Context(), p.ref)
			require.NoError(t, err)
		})
	}
}

func TestFundedLaneRuntimeWriteCTEConsumedQueueReplayPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	require.NoError(t, f.admin.AutoMigrate(&Log{}))
	originalLogs := LOG_DB
	LOG_DB = f.admin
	t.Cleanup(func() { LOG_DB = originalLogs })
	grant := f.grant("write-cte-consumed")
	_, err := f.r.FundGrant(t.Context(), grant, "write-cte-consumed-fund", 100, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	ref, log := fundedLaneLogFixture(t, f, grant, "write-cte-consumed-owner")
	require.NoError(t, LOG_DB.Create(&log).Error)
	processed, err := f.r.ProjectStatistics(t.Context(), 32)
	require.NoError(t, err)
	require.Equal(t, 1, processed)
	dueFundedLaneLog(t, f, ref.RequestID)
	processed, err = f.r.ReconcileUsageLogs(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, 1, processed)
	for _, table := range []string{"billing_lane_projection_pending_v1", "billing_lane_log_pending_v1"} {
		var pending int64
		require.NoError(t, f.admin.Table("public."+table).Where("request_id=?", ref.RequestID).Count(&pending).Error)
		require.Zero(t, pending)
	}
	before := fundedOwnerFinancialSnapshot(t, f, fundedOwnerStage{ref: ref})
	var originalLog Log
	require.NoError(t, LOG_DB.First(&originalLog, log.Id).Error)
	replayed, err := f.r.Settle(t.Context(), ref)
	require.NoError(t, err)
	assert.True(t, replayed.Committed)
	assert.True(t, replayed.Replayed)
	assert.Equal(t, ref.RequestID, replayed.AccountingEventID)
	assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, fundedOwnerStage{ref: ref}))
	processed, err = f.r.ProjectStatistics(t.Context(), 32)
	require.NoError(t, err)
	assert.Zero(t, processed)
	processed, err = f.r.ReconcileUsageLogs(t.Context(), 1)
	require.NoError(t, err)
	assert.Zero(t, processed)
	var afterLog Log
	require.NoError(t, LOG_DB.First(&afterLog, log.Id).Error)
	assert.Equal(t, originalLog, afterLog)
	assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, fundedOwnerStage{ref: ref}))
}
