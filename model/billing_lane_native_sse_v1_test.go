package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const laneSSERequest = `{"model":"fixture-model","messages":[{"role":"user","content":"fixture"}],"max_tokens":10,"stream":true,"stream_options":{"include_usage":true}}`
const laneSSEFirst = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[{"index":0,"delta":{"role":"assistant","content":"one"},"finish_reason":null}],"usage":null}` + "\n\n"
const laneSSEFinish = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[{"index":0,"delta":{"content":"two"},"finish_reason":"stop"}],"usage":null}` + "\n\n"
const laneSSEUsage = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}` + "\n\n"
const laneSSEDone = "data: [DONE]\n\n"

type laneSSEProbe struct {
	transport                          *paidLaneV1LoopbackSSETransport
	requests, headers, complete, abort atomic.Int64
	duration                           atomic.Int64
	arrived, firstBody                 chan struct{}
	releaseHeaders, releaseBody        func()
}

type laneSSEStartResult struct {
	custody *paidLaneV1SSECustody
	err     error
}

func newLaneSSEProbe(t *testing.T, cap billingLaneV1LabCapability, holdHeaders, holdBody bool, duration time.Duration, tail string) *laneSSEProbe {
	t.Helper()
	p := &laneSSEProbe{arrived: make(chan struct{}), firstBody: make(chan struct{})}
	headers, body := make(chan struct{}), make(chan struct{})
	var headerOnce, bodyOnce, arrivedOnce, firstOnce sync.Once
	p.releaseHeaders = func() { headerOnce.Do(func() { close(headers) }) }
	p.releaseBody = func() { bodyOnce.Do(func() { close(body) }) }
	if !holdHeaders {
		p.releaseHeaders()
	}
	if !holdBody {
		p.releaseBody()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || string(raw) != laneSSERequest {
			http.Error(w, "invalid synthetic native request", http.StatusBadRequest)
			return
		}
		arrivedOnce.Do(func() { close(p.arrived) })
		select {
		case <-headers:
		case <-r.Context().Done():
			p.abort.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		p.headers.Add(1)
		start := time.Now()
		_, _ = io.WriteString(w, laneSSEFirst)
		w.(http.Flusher).Flush()
		firstOnce.Do(func() { close(p.firstBody) })
		select {
		case <-body:
		case <-r.Context().Done():
			p.abort.Add(1)
			return
		}
		if duration != 0 {
			timer := time.NewTimer(duration)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				p.abort.Add(1)
				return
			}
		}
		if _, err := io.WriteString(w, tail); err == nil {
			p.duration.Store(int64(time.Since(start)))
			p.complete.Add(1)
		}
	}))
	transport, err := newPaidLaneV1LoopbackSSETransport(cap, server.URL+"/v1/chat/completions", 1)
	require.NoError(t, err)
	p.transport = transport
	t.Cleanup(func() {
		p.releaseHeaders()
		p.releaseBody()
		server.CloseClientConnections()
		server.Close()
		transport.client.CloseIdleConnections()
	})
	return p
}

func TestBillingLaneV1SSECustodyRemainsSealedAndProtocolSpecific(t *testing.T) {
	for _, endpoint := range []string{"http://example.com/v1/chat/completions", "https://127.0.0.1:8080/v1/chat/completions", "http://127.0.0.1:8080/other", "http://u:p@127.0.0.1:8080/v1/chat/completions", "http://127.0.0.1:8080/v1/chat/completions?retry=1"} {
		transport, err := newPaidLaneV1LoopbackSSETransport(billingLaneV1LabCapability{isolatedFixture: true}, endpoint, 1)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Nil(t, transport)
	}
	transport, err := newPaidLaneV1LoopbackSSETransport(billingLaneV1LabCapability{}, "http://127.0.0.1:8080/v1/chat/completions", 1)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Nil(t, transport)
	for _, attempt := range []*PaidLaneV1DispatchAttempt{nil, {}} {
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), nil)
		require.Error(t, err)
		require.Nil(t, custody)
	}
	for _, custody := range []*paidLaneV1SSECustody{nil, {}} {
		receipt, err := custody.Observe(t.Context())
		require.Error(t, err)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		custody.Close()
	}
	ref, quote, buffered, _ := laneV1SettlementPureFixture(t)
	sse := buffered
	sse.ProofKind = billingLaneV1NativeSSEUsageEvidence
	actual, err := settleBillingLaneV1Evidence(ref, quote, sse)
	require.NoError(t, err)
	require.Equal(t, 5, actual)
	for _, kind := range []string{"", "native_openai_chat_sse_v2", "NATIVE_OPENAI_CHAT_SSE_V1"} {
		sse.ProofKind = kind
		_, err := settleBillingLaneV1Evidence(ref, quote, sse)
		require.Error(t, err)
	}
}

func laneSSEAdmit(t *testing.T, f laneCommittedPGFixture, probe *laneSSEProbe, id string, leaseSeconds int64) (PaidLaneV1OwnerRef, paidlanequote.Quote) {
	t.Helper()
	user := User{Username: id, AffCode: id, Status: common.UserStatusEnabled, Role: common.RoleCommonUser,
		Quota: 1000, QuotaPaid: 1000, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, f.write.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "synthetic-native-sse-" + id, Name: id, Group: "fixture-group",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, f.write.Create(&token).Error)
	binding := billingLaneV1Binding{LaneID: id, Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
		TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
		var now int64
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, binding, id+"-fund", 100, now+leaseSeconds)
		return err
	}))
	_, quote, _, _ := laneV1SettlementPureFixture(t)
	quote.OutboundDigest = sha256.Sum256([]byte(laneSSERequest))
	raw, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	ref := PaidLaneV1OwnerRef{RequestID: id + "-request", LaneID: id, Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
		TokenFingerprint: binding.TokenFingerprint, TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1, QuoteDigest: digest, Reserved: 30}
	require.NoError(t, probe.transport.checkHold(ref, quote, []byte(laneSSERequest)), "input plus all output must be covered before Reserve")
	_, err = f.store.Reserve(t.Context(), ref, raw, "127.0.0.1")
	require.NoError(t, err)
	return ref, quote
}

func TestBillingLaneV1NativeSSELifecyclePostgres(t *testing.T) {
	f := laneCommittedPostgresFixtureFor(t, 5*time.Minute)
	old := f.seed(t, "sse-upgrade-buffered", true)
	_, err := f.store.Settle(t.Context(), old)
	require.NoError(t, err)
	for _, file := range []string{"17-sealed-used-return.sql", "18-sealed-dispatch-control-fence.sql", "19-sealed-native-sse-evidence.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		for range 2 {
			require.NoError(t, f.write.Exec(string(raw)).Error)
			f.assertState(t, old, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		}
	}
	for _, table := range []string{"returns", "used_returns"} {
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	t.Run("headers_release_scope_locks_120s_body_stop_and_rotation", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, true, false, 120*time.Second, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-long", 15)
		// A buffered request shares this grant and contributes its own distinct
		// kind to the exact terminal inventory used at closure.
		bufferedQuote := quote
		bufferedQuote.OutboundDigest = sha256.Sum256([]byte(laneFenceRequestBody))
		bufferedRaw, bufferedDigest, err := paidlanequote.Canonical(bufferedQuote)
		require.NoError(t, err)
		buffered := ref
		buffered.RequestID, buffered.QuoteDigest = "sse-long-buffered", bufferedDigest
		_, err = f.store.Reserve(t.Context(), buffered, bufferedRaw, "127.0.0.1")
		require.NoError(t, err)
		_, bufferedAttempt, err := f.store.PrepareFencedDispatch(t.Context(), buffered, bufferedQuote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		bufferedHTTP := newLaneFenceHTTPProbe(t, false)
		require.NoError(t, bufferedAttempt.Send(t.Context(), []byte(laneFenceRequestBody), bufferedHTTP.send))
		_, _, err = f.store.Observe(t.Context(), buffered, PaidLaneV1TerminalUsageProof{OutboundDigest: bufferedQuote.OutboundDigest,
			TerminalResponseDigest: sha256.Sum256([]byte(laneFenceNativeResponse)), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
		require.NoError(t, err)
		_, err = f.store.Settle(t.Context(), buffered)
		require.NoError(t, err)
		never := ref
		never.RequestID = "sse-long-never-sent"
		raw, _, err := paidlanequote.Canonical(quote)
		require.NoError(t, err)
		_, err = f.store.Reserve(t.Context(), never, raw, "127.0.0.1")
		require.NoError(t, err)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		var senderPID int
		require.NoError(t, f.write.Raw("SELECT pg_backend_pid()").Scan(&senderPID).Error)
		stopper, stopConn := laneFenceSeparateStore(t, f.store.cap)
		_, err = stopConn.ExecContext(t.Context(), "SET lock_timeout='10s'")
		require.NoError(t, err)
		var stopPID int
		require.NoError(t, stopConn.QueryRowContext(t.Context(), "SELECT pg_backend_pid()").Scan(&stopPID))
		type startResult struct {
			custody *paidLaneV1SSECustody
			err     error
		}
		started := make(chan startResult, 1)
		stopDone := make(chan error, 1)
		var workers sync.WaitGroup
		requestCtx, cancel := context.WithCancel(t.Context())
		t.Cleanup(func() { cancel(); probe.releaseHeaders(); probe.releaseBody(); workers.Wait() })
		workers.Go(func() {
			custody, err := attempt.startNativeSSE(requestCtx, []byte(laneSSERequest), probe.transport)
			started <- startResult{custody, err}
		})
		select {
		case <-probe.arrived:
		case <-time.After(3 * time.Second):
			t.Fatal("native request did not reach the loopback endpoint")
		}
		workers.Go(func() {
			stopDone <- stopper.db.WithContext(requestCtx).Transaction(func(tx *gorm.DB) error {
				_, err := stopBillingLaneV1GrantTx(tx, ref.binding())
				return err
			})
		})
		require.Eventually(t, func() bool {
			var blocked bool
			err := f.read.Raw("SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=? AND wait_event_type='Lock' AND ?=ANY(pg_blocking_pids(pid)))", stopPID, senderPID).Scan(&blocked).Error
			return err == nil && blocked
		}, 2*time.Second, 10*time.Millisecond, "stop must wait while actual native headers have not arrived")
		probe.releaseHeaders()
		var result startResult
		select {
		case result = <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("headers and COMMIT ACK did not hand off the original response")
		}
		require.NoError(t, result.err)
		require.NotNil(t, result.custody)
		t.Cleanup(result.custody.Close)
		select {
		case err := <-stopDone:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("stop still waits for the body after headers and fence COMMIT ACK")
		}
		require.Zero(t, probe.complete.Load())
		require.EqualValues(t, 1, probe.requests.Load())
		t.Logf("sse_header_fence sender_pid=%d stop_pid=%d upstream=1 stopped_before_body=true", senderPID, stopPID)
		_, secondAttempt, err := f.lookup.PrepareFencedDispatch(t.Context(), never, quote.OutboundDigest, "127.0.0.1")
		require.Error(t, err)
		require.Nil(t, secondAttempt)
		_, err = f.lookup.CancelBeforeDispatch(t.Context(), never)
		require.NoError(t, err)
		blockedClose, err := f.lookup.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), "sse-long-close", "sse-long-fund")
		require.Error(t, err)
		require.Equal(t, PaidLaneV1UsedReturnReceipt{}, blockedClose)
		// Same original User/Key and namespace. Both funding and the genuine
		// never-used return must commit before the original 120-second body ends.
		peer := ref.binding()
		peer.LaneID = "sse-long-peer"
		var peerLease int64
		require.NoError(t, f.read.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint+3600").Scan(&peerLease).Error)
		require.NoError(t, f.read.Transaction(func(tx *gorm.DB) error {
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, peer, "sse-long-peer-fund", 40, peerLease)
			return err
		}))
		require.NoError(t, f.read.Transaction(func(tx *gorm.DB) error { _, err := stopBillingLaneV1GrantTx(tx, peer); return err }))
		require.NoError(t, f.read.Transaction(func(tx *gorm.DB) error {
			_, _, err := returnUnusedPaidLaneGrantV1Tx(tx, f.store.cap, peer, "sse-long-peer-close", "sse-long-peer-fund")
			return err
		}))
		require.Zero(t, probe.complete.Load(), "root funding/return progress must precede the terminal response")
		copyOfAttempt := *attempt
		_, err = copyOfAttempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.Error(t, err)
		copyOfCustody := *result.custody
		observed, err := result.custody.Observe(requestCtx)
		require.NoError(t, err)
		require.True(t, observed.Committed)
		require.Equal(t, "lane_observed_v1", observed.State)
		require.Equal(t, 5, observed.Actual)
		require.GreaterOrEqual(t, time.Duration(probe.duration.Load()), 120*time.Second)
		require.EqualValues(t, 1, probe.complete.Load())
		_, err = copyOfCustody.Observe(t.Context())
		require.Error(t, err, "a copied custody cannot read or observe a second time")
		var expired bool
		require.NoError(t, f.read.Raw("SELECT lease_expires_at < floor(extract(epoch FROM clock_timestamp()))::bigint FROM public.billing_lane_grants_v1 WHERE lane_id=? AND funding_epoch=1", ref.LaneID).Scan(&expired).Error)
		require.True(t, expired, "the admitted body genuinely outlived its original lease")
		// This branch proves a new connection/object can recover. The separate
		// child-process case below proves actual process death and replacement.
		replacement, _ := laneFenceSeparateStore(t, f.store.cap)
		for range 2 {
			settled, err := replacement.Settle(t.Context(), ref)
			require.NoError(t, err)
			require.Equal(t, ref.RequestID, settled.AccountingEventID)
		}
		usage := billingLaneV1UsageEvidence{}
		require.NoError(t, f.read.Table("public.billing_lane_usage_evidence_v1").Where("request_id=?", ref.RequestID).Take(&usage).Error)
		require.Equal(t, billingLaneV1NativeSSEUsageEvidence, usage.ProofKind)
		digest := sha256.Sum256([]byte(laneSSEFirst + laneSSEFinish + laneSSEUsage + laneSSEDone))
		require.Equal(t, hex.EncodeToString(digest[:]), usage.TerminalResponseDigest)
		_, _, err = replacement.Observe(t.Context(), ref, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
			TerminalResponseDigest: digest, PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
		require.Error(t, err, "same counts and bytes with the buffered kind are not an SSE replay")
		closed, err := replacement.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), "sse-long-close", "sse-long-fund")
		require.NoError(t, err)
		require.Equal(t, 90, closed.ReturnedQuota)
		require.Equal(t, 10, closed.SpentQuota)
		require.Equal(t, 2, closed.SettledRequests)
		require.Equal(t, 1, closed.CancelledRequests)
		next := ref.binding()
		next.Epoch, next.Generation = 2, 2
		var nextLease int64
		require.NoError(t, f.read.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint+3600").Scan(&nextLease).Error)
		require.NoError(t, replacement.db.Transaction(func(tx *gorm.DB) error {
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, next, "sse-long-next-fund", 100, nextLease)
			return err
		}))
		replayed, err := replacement.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), "sse-long-close", "sse-long-fund")
		require.NoError(t, err)
		require.True(t, replayed.Replayed)
		require.Equal(t, closed.InventoryDigest, replayed.InventoryDigest)
		var account User
		var key Token
		require.NoError(t, f.read.First(&account, ref.UserID).Error)
		require.NoError(t, f.read.First(&key, ref.TokenID).Error)
		require.Equal(t, 890, account.QuotaPaid, "1000 - first spent 10 - next prefunding 100; no duplicate return")
		require.Equal(t, account.QuotaPaid, key.RemainQuota)
		require.Equal(t, 7, key.UsedQuota)
		require.EqualValues(t, 1, probe.requests.Load())
		t.Logf("sse_lifecycle duration_seconds=%.6f sse_upstream=1 buffered_upstream=%d settled=2 canceled=1 spent=10 returned=90 next_epoch=2 root_paid=890", time.Duration(probe.duration.Load()).Seconds(), bufferedHTTP.requests.Load())
	})
	for _, mode := range []string{"lose_ack_after_commit", "reject_before_commit", "cancel_after_commit"} {
		t.Run("headers_"+mode+"_keeps_original_hold", func(t *testing.T) {
			probe := newLaneSSEProbe(t, f.store.cap, false, true, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
			ref, quote := laneSSEAdmit(t, f, probe, "sse-head-"+strings.ReplaceAll(mode, "_", "-"), 3600)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, attempt, err := f.store.PrepareFencedDispatch(ctx, ref, quote.OutboundDigest, "127.0.0.1")
			require.NoError(t, err)
			f.pool.mode = mode
			if mode == "cancel_after_commit" {
				f.pool.cancelAfter = cancel
			}
			custody, err := attempt.startNativeSSE(ctx, []byte(laneSSERequest), probe.transport)
			require.Error(t, err)
			require.Nil(t, custody)
			if mode == "lose_ack_after_commit" {
				require.ErrorIs(t, err, errLaneFixtureCommitACK)
				require.True(t, f.pool.lastCommitApplied)
			}
			require.Eventually(t, func() bool { return probe.abort.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
			require.EqualValues(t, 1, probe.requests.Load())
			require.Zero(t, probe.complete.Load())
			f.assertState(t, ref, "lane_dispatched_v1", 70, 30, 0, 1, 0, 0)
			_, replay, err := f.lookup.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
			require.Error(t, err)
			require.Nil(t, replay)
		})
	}
	t.Run("malformed_terminal_retains_hold", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-truncated", 3600)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		receipt, err := custody.Observe(t.Context())
		require.Error(t, err)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		f.assertState(t, ref, "lane_dispatched_v1", 70, 30, 0, 1, 0, 0)
	})
	t.Run("observed_commit_loss_recovers_on_original_owner", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-observe-ack", 3600)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		f.pool.mode = "lose_ack_after_commit"
		receipt, err := custody.Observe(t.Context())
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		require.True(t, f.pool.lastCommitApplied)
		f.assertState(t, ref, "lane_observed_v1", 70, 30, 0, 1, 0, 0)
		replacement, _ := laneFenceSeparateStore(t, f.store.cap)
		_, secondAttempt, err := replacement.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.Error(t, err)
		require.Nil(t, secondAttempt)
		f.pool.mode = "lose_ack_after_commit"
		receipt, err = f.store.Settle(t.Context(), ref)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		replayed, err := replacement.Settle(t.Context(), ref)
		require.NoError(t, err)
		require.True(t, replayed.Committed)
		require.True(t, replayed.Replayed)
		f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		require.EqualValues(t, 1, probe.requests.Load())
	})
	t.Run("covered_output_requires_full_input_plus_output_hold", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-insufficient-hold", 3600)
		_, err := f.store.CancelBeforeDispatch(t.Context(), ref)
		require.NoError(t, err)
		ref.RequestID += "-small"
		ref.Reserved = 20
		raw, _, err := paidlanequote.Canonical(quote)
		require.NoError(t, err)
		_, err = f.store.Reserve(t.Context(), ref, raw, "127.0.0.1")
		require.NoError(t, err)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.ErrorIs(t, err, paidlanebound.ErrInsufficientHold)
		require.Nil(t, custody)
		require.Zero(t, probe.requests.Load())
	})
	t.Run("observed_writer_sigkill_replacement_settles_once", func(t *testing.T) {
		assertLaneSSEProcessRecovery(t, f)
	})
	t.Run("original_cancel_cannot_be_detached_before_headers", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, true, true, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-original-cancel", 3600)
		// Active native transaction cancellation may discard its pinned SQL
		// connection. Keep that destructive transport on its own connection;
		// the fixture's bootstrap writer must remain usable by later cases.
		actor, _ := laneFenceSeparateStore(t, f.store.cap)
		original, cancel := context.WithCancel(t.Context())
		_, attempt, err := actor.PrepareFencedDispatch(original, ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		done := make(chan laneSSEStartResult, 1)
		var workers sync.WaitGroup
		t.Cleanup(func() { cancel(); probe.releaseHeaders(); probe.releaseBody(); workers.Wait() })
		workers.Go(func() {
			custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
			if custody != nil {
				custody.Close()
			}
			done <- laneSSEStartResult{custody, err}
		})
		select {
		case <-probe.arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("native request did not arrive")
		}
		cancel()
		select {
		case result := <-done:
			require.Nil(t, result.custody)
			require.Error(t, result.err)
		case <-time.After(2 * time.Second):
			t.Fatal("original request cancellation did not close the native handshake")
		}
		require.Eventually(t, func() bool { return probe.abort.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
		f.assertState(t, ref, "lane_dispatched_v1", 70, 30, 0, 1, 0, 0)
		var alive int
		require.NoError(t, f.write.Raw("SELECT 1").Scan(&alive).Error)
		require.Equal(t, 1, alive)
	})
	t.Run("original_cancel_after_handoff_retains_unmeasured_owner", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, false, true, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-body-cancel", 3600)
		actor, _ := laneFenceSeparateStore(t, f.store.cap)
		original, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, attempt, err := actor.PrepareFencedDispatch(original, ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		cancel()
		receipt, err := custody.Observe(t.Context())
		require.Error(t, err)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		require.Eventually(t, func() bool { return probe.abort.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
		f.assertState(t, ref, "lane_dispatched_v1", 70, 30, 0, 1, 0, 0)
	})
	t.Run("postgres_disconnect_during_headers_closes_body_without_ack", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, true, true, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "sse-db-disconnect", 3600)
		actor, conn := laneFenceSeparateStore(t, f.store.cap)
		var pid int
		require.NoError(t, conn.QueryRowContext(t.Context(), "SELECT pg_backend_pid()").Scan(&pid))
		_, attempt, err := actor.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		done := make(chan laneSSEStartResult, 1)
		var workers sync.WaitGroup
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(func() { cancel(); probe.releaseHeaders(); probe.releaseBody(); workers.Wait() })
		workers.Go(func() {
			custody, err := attempt.startNativeSSE(ctx, []byte(laneSSERequest), probe.transport)
			if custody != nil {
				custody.Close()
			}
			done <- laneSSEStartResult{custody, err}
		})
		select {
		case <-probe.arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("native request did not arrive")
		}
		var terminated bool
		require.NoError(t, f.read.Raw("SELECT pg_terminate_backend(?)", pid).Scan(&terminated).Error)
		require.True(t, terminated)
		probe.releaseHeaders()
		select {
		case result := <-done:
			require.Nil(t, result.custody)
			require.Error(t, result.err)
		case <-time.After(3 * time.Second):
			t.Fatal("lost PostgreSQL connection was not rejected")
		}
		require.Eventually(t, func() bool { return probe.abort.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
		require.EqualValues(t, 1, probe.requests.Load())
		f.assertState(t, ref, "lane_dispatched_v1", 70, 30, 0, 1, 0, 0)
	})
}
