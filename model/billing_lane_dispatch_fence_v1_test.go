package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const laneFenceRequestBody = `{"model":"fixture-model","messages":[{"role":"user","content":"fixture"}],"max_tokens":10,"stream":false}`
const laneFenceNativeResponse = `{"object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`

type laneFenceHTTPProbe struct {
	requests, headers, complete atomic.Int64
	arrived                     chan struct{}
	release                     func()
	send                        func(context.Context, []byte) error
}

// Real loopback HTTP, with redirects, reusable connections and body replay
// disabled. Request arrival, response headers and complete native body reads
// are separately observable. No provider account or external URL is involved.
func newLaneFenceHTTPProbe(t *testing.T, blocked bool) *laneFenceHTTPProbe {
	t.Helper()
	p := &laneFenceHTTPProbe{arrived: make(chan struct{})}
	release := make(chan struct{})
	var releaseOnce, arrivedOnce sync.Once
	p.release = func() { releaseOnce.Do(func() { close(release) }) }
	if !blocked {
		p.release()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || string(body) != laneFenceRequestBody {
			http.Error(w, "invalid fixture body", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(laneFenceNativeResponse)))
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		arrivedOnce.Do(func() { close(p.arrived) })
		select {
		case <-release:
			_, _ = io.WriteString(w, laneFenceNativeResponse)
		case <-r.Context().Done():
		}
	}))
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() { p.release(); transport.CloseIdleConnections(); server.Close() })
	p.send = func(ctx context.Context, body []byte) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.GetBody = nil
		response, err := client.Do(req)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		p.headers.Add(1)
		native, err := io.ReadAll(response.Body)
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK || string(native) != laneFenceNativeResponse {
			return errBillingLaneV1Owner
		}
		p.complete.Add(1)
		return nil
	}
	return p
}

func TestBillingLaneV1DispatchAttemptHasNoDefaultCapability(t *testing.T) {
	ref, q, _, _ := laneV1SettlementPureFixture(t)
	for _, store := range []*PaidLaneV1Store{nil, {}} {
		receipt, attempt, err := store.PrepareFencedDispatch(t.Context(), ref, q.OutboundDigest, "127.0.0.1")
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Nil(t, attempt)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
	}
	for _, attempt := range []*PaidLaneV1DispatchAttempt{nil, {}} {
		called := false
		err := attempt.Send(t.Context(), []byte(laneFenceRequestBody), func(context.Context, []byte) error { called = true; return nil })
		require.Error(t, err)
		require.False(t, called)
	}
}

func laneFenceSeparateStore(t *testing.T, cap billingLaneV1LabCapability) (*PaidLaneV1Store, *sql.Conn) {
	t.Helper()
	pool, err := DB.DB()
	require.NoError(t, err)
	conn, err := pool.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.ExecContext(t.Context(), "SET lane_v1.fixture_mode='isolated'")
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	return &PaidLaneV1Store{db: db, cap: cap}, conn
}

func TestBillingLaneV1FinalDispatchFencePostgres(t *testing.T) {
	f := laneCommittedPostgresFixture(t)
	var senderPID int
	require.NoError(t, f.write.Raw("SELECT pg_backend_pid()").Scan(&senderPID).Error)
	body := []byte(laneFenceRequestBody)
	_, quote, _, _ := laneV1SettlementPureFixture(t)
	quote.OutboundDigest = sha256.Sum256(body)
	raw, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	// Keep the existing grant fixture's original never-sent owner as a durable
	// cancellation, then admit a separate owner for these actual HTTP bytes.
	admit := func(t *testing.T, id string) PaidLaneV1OwnerRef {
		t.Helper()
		ref := f.seed(t, id, false)
		_, err := f.store.CancelBeforeDispatch(t.Context(), ref)
		require.NoError(t, err)
		ref.RequestID, ref.QuoteDigest = ref.RequestID+"-wire", digest
		_, err = f.store.Reserve(t.Context(), ref, raw, "127.0.0.1")
		require.NoError(t, err)
		return ref
	}
	prepare := func(t *testing.T, id string, ctx context.Context, store *PaidLaneV1Store) (PaidLaneV1OwnerRef, *PaidLaneV1DispatchAttempt) {
		t.Helper()
		ref := admit(t, id)
		receipt, attempt, err := store.PrepareFencedDispatch(ctx, ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		require.False(t, receipt.Replayed)
		require.NotNil(t, attempt)
		return ref, attempt
	}
	stop := func(ref PaidLaneV1OwnerRef) error {
		return f.read.Transaction(func(tx *gorm.DB) error { _, err := stopBillingLaneV1GrantTx(tx, ref.binding()); return err })
	}
	legacy, oldAttempt := prepare(t, "wire-before-control-upgrade", t.Context(), f.store)
	preUpgrade := newLaneFenceHTTPProbe(t, false)
	require.Error(t, oldAttempt.Send(t.Context(), body, preUpgrade.send), "missing phase-fence schema must prevent HTTP")
	require.Zero(t, preUpgrade.requests.Load())
	for _, name := range []string{"17-sealed-used-return.sql", "18-sealed-dispatch-control-fence.sql"} {
		ddl, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", name))
		require.NoError(t, err)
		for range 2 {
			require.NoError(t, f.write.Exec(string(ddl)).Error)
			f.assertState(t, legacy, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
		}
	}
	// Explicit fixture-only unseal for the integrated generation rollover.
	require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_used_returns_v1 DROP CONSTRAINT billing_lane_used_returns_v1_sealed").Error)

	t.Run("lost_mark_commit_ack_cannot_mint_attempt", func(t *testing.T) {
		ref := admit(t, "wire-lost-mark-ack")
		f.pool.mode = "lose_ack_after_commit"
		receipt, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.Nil(t, attempt)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		_, replacement, err := f.lookup.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.Error(t, err)
		require.Nil(t, replacement)
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("committed_stop_after_mark_prevents_http", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-stop-first", t.Context(), f.store)
		require.NoError(t, stop(ref))
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		require.Zero(t, probe.requests.Load())
		_, again, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.Error(t, err)
		require.Nil(t, again, "another process cannot turn the retained dispatch mark into another attempt")
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("http_first_stop_waits_for_complete_native_read", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-send-first", t.Context(), f.store)
		copyOfAttempt := *attempt
		probe := newLaneFenceHTTPProbe(t, true)
		sendDone := make(chan error, 1)
		go func() { sendDone <- attempt.Send(t.Context(), body, probe.send) }()
		select {
		case <-probe.arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("loopback request did not arrive")
		}
		require.Eventually(t, func() bool { return probe.headers.Load() == 1 }, time.Second, time.Millisecond)
		require.Zero(t, probe.complete.Load(), "response headers alone are not complete usage evidence")
		// Same-generation money work and another real HTTP request must commit
		// while the first response body is still blocked. The control fence must
		// not turn each long response into an exclusive grant/accounting lock.
		peer := ref
		peer.RequestID += "-peer"
		_, err := f.lookup.Reserve(t.Context(), peer, raw, "127.0.0.1")
		require.NoError(t, err)
		_, peerAttempt, err := f.lookup.PrepareFencedDispatch(t.Context(), peer, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		peerProbe := newLaneFenceHTTPProbe(t, false)
		require.NoError(t, peerAttempt.Send(t.Context(), body, peerProbe.send))
		require.EqualValues(t, 1, peerProbe.complete.Load())
		_, _, err = f.lookup.Observe(t.Context(), peer, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
			TerminalResponseDigest: sha256.Sum256([]byte(laneFenceNativeResponse)), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
		require.NoError(t, err)
		_, err = f.lookup.Settle(t.Context(), peer)
		require.NoError(t, err)
		require.Zero(t, probe.complete.Load())
		// Direct phase SQL cannot bypass the control held by the sender. The
		// trigger rejects reverse lock order immediately, preserving the grant.
		err = f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Update("phase", "stopped").Error
		var lockError *pgconn.PgError
		require.ErrorAs(t, err, &lockError)
		require.Equal(t, "55P03", lockError.Code)
		var stopperPID int
		require.NoError(t, f.read.Raw("SELECT pg_backend_pid()").Scan(&stopperPID).Error)
		stopDone := make(chan error, 1)
		go func() { stopDone <- stop(ref) }()
		require.Eventually(t, func() bool {
			var blocked bool
			return DB.Raw("SELECT ? = ANY(pg_blocking_pids(?))", senderPID, stopperPID).Scan(&blocked).Error == nil && blocked
		}, time.Second, 5*time.Millisecond, "actual PostgreSQL stop must wait behind the sending control SHARE lock")
		select {
		case err := <-stopDone:
			t.Fatalf("stop returned before the response body was released: %v", err)
		default:
		}
		probe.release()
		require.NoError(t, <-sendDone)
		require.NoError(t, <-stopDone)
		require.EqualValues(t, 1, probe.requests.Load())
		require.EqualValues(t, 1, probe.complete.Load())
		require.Error(t, copyOfAttempt.Send(t.Context(), body, probe.send))
		require.EqualValues(t, 1, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 75, 20, 5, 1, 0, 0)
		// The original terminal response can settle after stop. No new grant,
		// root debit, or second HTTP request is needed for its accounting.
		var terminal struct {
			Usage struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
				Total      int `json:"total_tokens"`
			} `json:"usage"`
		}
		require.NoError(t, common.Unmarshal([]byte(laneFenceNativeResponse), &terminal))
		_, _, err = f.store.Observe(t.Context(), ref, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
			TerminalResponseDigest: sha256.Sum256([]byte(laneFenceNativeResponse)), PromptTokens: terminal.Usage.Prompt,
			CompletionTokens: terminal.Usage.Completion, TotalTokens: terminal.Usage.Total})
		require.NoError(t, err)
		_, err = f.store.Settle(t.Context(), ref)
		require.NoError(t, err)
		f.assertState(t, ref, "lane_settled_v1", 90, 0, 10, 0, 1, 0)
		closed, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.Equal(t, 90, closed.ReturnedQuota)
		require.Equal(t, 10, closed.SpentQuota)
		require.Equal(t, 2, closed.SettledRequests)
		require.Equal(t, 1, closed.CancelledRequests)
		// A new funded generation can now use its own fresh attempt. The old
		// process copy and a reconstructed old request still cannot send.
		next := ref
		next.Epoch, next.Generation, next.RequestID = 2, 2, "wire-send-first-generation-two"
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			var now int64
			if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
				return err
			}
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, next.binding(), "wire-generation-two-fund", 100, now+3600)
			return err
		}))
		require.Error(t, copyOfAttempt.Send(t.Context(), body, probe.send))
		_, stale, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.Error(t, err)
		require.Nil(t, stale)
		require.EqualValues(t, 1, probe.requests.Load())
		_, err = f.store.Reserve(t.Context(), next, raw, "127.0.0.1")
		require.NoError(t, err)
		_, nextAttempt, err := f.store.PrepareFencedDispatch(t.Context(), next, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		nextProbe := newLaneFenceHTTPProbe(t, false)
		require.NoError(t, nextAttempt.Send(t.Context(), body, nextProbe.send))
		_, _, err = f.store.Observe(t.Context(), next, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
			TerminalResponseDigest: sha256.Sum256([]byte(laneFenceNativeResponse)), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
		require.NoError(t, err)
		_, err = f.store.Settle(t.Context(), next)
		require.NoError(t, err)
		var user User
		var key Token
		var active billingLaneV1Grant
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&key, ref.TokenID).Error)
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=2", ref.LaneID).Take(&active).Error)
		require.Equal(t, 890, user.QuotaPaid)
		require.Equal(t, 890, key.RemainQuota)
		require.Equal(t, 95, active.PaidAvailable)
		require.Equal(t, 5, active.Spent)
		require.Zero(t, active.Held)
		replayed, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, replayed.Replayed)
		require.Equal(t, closed.InventoryDigest, replayed.InventoryDigest)
	})

	t.Run("cancelled_original_context_cannot_be_replaced", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		ref, attempt := prepare(t, "wire-cancel-before", ctx, f.store)
		cancel()
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(context.Background(), body, probe.send))
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("cancelled_while_waiting_for_control_never_sends", func(t *testing.T) {
		// pgx may discard a connection after canceling a blocked query. Keep
		// that real failure on this sender's connection, not the fixture writer.
		store, _ := laneFenceSeparateStore(t, f.store.cap)
		ref, attempt := prepare(t, "wire-cancel-lock", t.Context(), store)
		blocking := f.read.Begin()
		require.NoError(t, blocking.Error)
		var control billingLaneV1Control
		require.NoError(t, blocking.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
			Table("public.billing_lane_controls_v1").Where("lane_id=?", ref.LaneID).Take(&control).Error)
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(ctx, body, probe.send))
		require.NoError(t, blocking.Rollback().Error)
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("cancellation_after_headers_keeps_original_hold", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store, _ := laneFenceSeparateStore(t, f.store.cap)
		ref, attempt := prepare(t, "wire-cancel-headers", ctx, store)
		probe := newLaneFenceHTTPProbe(t, true)
		done := make(chan error, 1)
		go func() { done <- attempt.Send(ctx, body, probe.send) }()
		require.Eventually(t, func() bool { return probe.headers.Load() == 1 }, 2*time.Second, time.Millisecond)
		cancel()
		require.Error(t, <-done)
		probe.release()
		require.EqualValues(t, 1, probe.requests.Load())
		require.Zero(t, probe.complete.Load())
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("changed_body_burns_attempt_without_http", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-changed-body", t.Context(), f.store)
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(t.Context(), append(bytes.Clone(body), ' '), probe.send))
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("original_key_revision_change_prevents_http", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-key-revision", t.Context(), f.store)
		require.NoError(t, f.write.Model(&Token{}).Where("id=?", ref.TokenID).Update("cache_revision", 2).Error)
		probe := newLaneFenceHTTPProbe(t, false)
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("disabled_phase_guard_prevents_http", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-disabled-guard", t.Context(), f.store)
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_grants_v1 DISABLE TRIGGER billing_lane_grants_v1_dispatch_control").Error)
		t.Cleanup(func() {
			require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_grants_v1 ENABLE TRIGGER billing_lane_grants_v1_dispatch_control").Error)
		})
		probe := newLaneFenceHTTPProbe(t, false)
		require.ErrorContains(t, attempt.Send(t.Context(), body, probe.send), "lane final dispatch control guard is unavailable")
		require.Zero(t, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("lost_fence_commit_ack_never_repeats_http", func(t *testing.T) {
		ref, attempt := prepare(t, "wire-lost-ack", t.Context(), f.store)
		probe := newLaneFenceHTTPProbe(t, false)
		f.pool.mode = "lose_ack_after_commit"
		require.ErrorIs(t, attempt.Send(t.Context(), body, probe.send), errLaneFixtureCommitACK)
		require.EqualValues(t, 1, probe.requests.Load())
		require.EqualValues(t, 1, probe.complete.Load())
		require.Error(t, attempt.Send(t.Context(), body, probe.send))
		require.EqualValues(t, 1, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
	})

	for _, afterHTTP := range []bool{false, true} {
		name := "db_closed_before_http"
		if afterHTTP {
			name = "db_terminated_after_headers"
		}
		t.Run(name, func(t *testing.T) {
			store, conn := laneFenceSeparateStore(t, f.store.cap)
			ref, attempt := prepare(t, name, t.Context(), store)
			probe := newLaneFenceHTTPProbe(t, afterHTTP)
			if afterHTTP {
				var pid int
				require.NoError(t, store.db.Raw("SELECT pg_backend_pid()").Scan(&pid).Error)
				done := make(chan error, 1)
				go func() { done <- attempt.Send(t.Context(), body, probe.send) }()
				require.Eventually(t, func() bool { return probe.headers.Load() == 1 }, 2*time.Second, time.Millisecond)
				var terminated bool
				require.NoError(t, f.read.Raw("SELECT pg_terminate_backend(?)", pid).Scan(&terminated).Error)
				require.True(t, terminated)
				probe.release()
				require.Error(t, <-done, "complete HTTP cannot hide a lost database fence")
				require.EqualValues(t, 1, probe.requests.Load())
				require.EqualValues(t, 1, probe.complete.Load())
			} else {
				require.NoError(t, conn.Close())
				require.Error(t, attempt.Send(t.Context(), body, probe.send))
				require.Zero(t, probe.requests.Load())
			}
			require.Error(t, attempt.Send(t.Context(), body, probe.send))
			_, replacement, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
			require.Error(t, err)
			require.Nil(t, replacement)
			f.assertState(t, ref, "lane_dispatched_v1", 80, 20, 0, 1, 0, 0)
		})
	}
}
