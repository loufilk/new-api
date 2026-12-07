package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A stub of COMMIT results, NOT a PostgreSQL/fault/reconciliation test.
type paidLanePortStub struct {
	calls []paidLaneOwnerEvent
	ack   func(paidLaneOwnerEvent) (paidLaneOwnerAck, error)
}

func (p *paidLanePortStub) apply(_ context.Context, e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
	p.calls = append(p.calls, e)
	return p.ack(e)
}

const paidLaneTestBody = `{"model":"test-model","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10}`

func paidLaneAdapterFixture(t *testing.T) (*paidLaneOwnerAdapter, *paidLanePortStub, *gin.Context, *relaycommon.RelayInfo, *dto.Usage) {
	t.Helper()
	p := &paidLanePortStub{}
	info := &relaycommon.RelayInfo{
		RequestId: "lane-service-test", UserId: 41, TokenId: 42, TokenKey: "synthetic-not-a-key", UsingGroup: "fixed-group",
		OriginModelName: "test-model", RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta:                   &relaycommon.ChannelMeta{ChannelId: 43, ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "test-model"},
		NativeBufferedOpenAIChatUsage: true,
		PriceData:                     hosttypes.PriceData{ModelRatio: 2, CompletionRatio: 3, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: .5}},
	}
	quote, err := freezePaidLaneTextQuote(info, []byte(paidLaneTestBody), 10, 4)
	require.NoError(t, err)
	digest, err := quote.digest()
	require.NoError(t, err)
	ref := paidLaneOwnerRef{RequestID: info.RequestId, LaneID: "lane-1", Epoch: 1, Generation: 2,
		UserID: info.UserId, TokenID: info.TokenId, TokenFingerprint: model.BillingTokenFingerprint(info.TokenKey),
		TokenRevision: 1, UserAuthVersion: 2, UserRevision: 3, Reserved: 80, QuoteDigest: digest}
	s, err := newPaidLaneOwnerAdapter(p, ref, quote)
	require.NoError(t, err)
	return s, p, testGinContext(t), info, &dto.Usage{PromptTokens: 10, CompletionTokens: 4, TotalTokens: 14}
}

func TestPaidLaneAdapterDispatchOneShot(t *testing.T) {
	for _, mode := range []string{"fresh", "replay", "unknown_commit", "wrong_owner"} {
		t.Run(mode, func(t *testing.T) {
			s, p, _, _, _ := paidLaneAdapterFixture(t)
			p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
				a := paidLaneOwnerAck{Owner: e.Owner, State: "lane_dispatched_v1", FreshDispatchCommitted: mode == "fresh"}
				if mode == "unknown_commit" {
					return a, context.DeadlineExceeded
				}
				if mode == "wrong_owner" {
					a.Owner.TokenID++
				}
				return a, nil
			}
			var wg sync.WaitGroup
			results := make(chan bool, 16)
			for range 16 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					allowed, _ := s.dispatch(t.Context(), []byte(paidLaneTestBody))
					results <- allowed
				}()
			}
			wg.Wait()
			close(results)
			allowed := 0
			for result := range results {
				if result {
					allowed++
				}
			}
			want := 0
			if mode == "fresh" {
				want = 1
			}
			require.Equal(t, want, allowed)
			require.Len(t, p.calls, 1)
			require.Error(t, s.releaseNeverDispatched(t.Context()))
			require.Len(t, p.calls, 1, "ambiguous dispatch cannot enter refund port")
		})
	}
}

func TestPaidLaneAdapterCancelledDispatchAcknowledgementCannotSend(t *testing.T) {
	s, p, _, _, _ := paidLaneAdapterFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		cancel()
		return paidLaneOwnerAck{Owner: e.Owner, State: "lane_dispatched_v1", FreshDispatchCommitted: true}, nil
	}
	allowed, err := s.dispatch(ctx, []byte(paidLaneTestBody))
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, allowed, "a late acknowledgement cannot authorize transport after cancellation")
	allowed, err = s.dispatch(t.Context(), []byte(paidLaneTestBody))
	require.Error(t, err)
	require.False(t, allowed, "a new context cannot retry an uncertain original dispatch")
	require.Error(t, s.releaseNeverDispatched(t.Context()))
	require.Len(t, p.calls, 1, "retain the original hold; do not redispatch or refund")
}

func TestPaidLaneAdapterCancelledTerminalAcknowledgementRemainsUnconfirmed(t *testing.T) {
	for _, cancelledAction := range []string{"observe", "settle"} {
		t.Run(cancelledAction, func(t *testing.T) {
			s, p, c, info, usage := paidLaneAdapterFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
				ack := paidLaneOwnerAck{Owner: e.Owner, State: "lane_observed_v1", Actual: 22}
				if e.Action == "settle" {
					ack.State, ack.AccountingEventID = "lane_settled_v1", e.Owner.RequestID
				}
				if e.Action == cancelledAction {
					cancel()
				}
				return ack, nil
			}
			owned, err := s.observeAndSettle(ctx, c, info, usage)
			require.True(t, owned, "cancellation must not enable the ordinary billing fallback")
			require.ErrorIs(t, err, context.Canceled)
			require.Error(t, s.releaseNeverDispatched(t.Context()))
			wantCalls := 1
			if cancelledAction == "settle" {
				wantCalls = 2
			}
			require.Len(t, p.calls, wantCalls)
		})
	}
}

func TestPaidLaneAdapterOriginalQuoteCounterOwnership(t *testing.T) {
	s, p, c, info, usage := paidLaneAdapterFixture(t)
	info.PriceData.ModelRatio = 999 // new config cannot reprice an existing owner
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		a := paidLaneOwnerAck{Owner: e.Owner, Actual: 22}
		switch e.Action {
		case "observe":
			a.State = "lane_observed_v1"
			require.Equal(t, 22, e.Actual)
		case "settle":
			a.State = "lane_settled_v1"
			a.AccountingEventID = e.Owner.RequestID
			require.Zero(t, e.Actual)
		default:
			t.Fatalf("unexpected %s", e.Action)
		}
		return a, nil
	}
	owned, err := s.observeAndSettle(t.Context(), c, info, usage)
	require.True(t, owned)
	require.NoError(t, err)
	require.Len(t, p.calls, 2)
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		return paidLaneOwnerAck{Owner: e.Owner, State: "lane_settled_v1", Actual: 22, AccountingEventID: e.Owner.RequestID}, nil
	}
	owned, err = s.observeAndSettle(t.Context(), c, info, usage)
	require.True(t, owned)
	require.NoError(t, err)
	require.Len(t, p.calls, 3, "acknowledged terminal replay does not settle again")
}

func TestPaidLaneAdapterCounterProofAndFailureRemainOwned(t *testing.T) {
	for _, mode := range []string{"missing_event", "wrong_event", "observe_failure", "over_cap", "changed_actual"} {
		t.Run(mode, func(t *testing.T) {
			s, p, c, info, usage := paidLaneAdapterFixture(t)
			p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
				a := paidLaneOwnerAck{Owner: e.Owner, State: "lane_settled_v1", Actual: 22}
				switch mode {
				case "wrong_event":
					a.AccountingEventID = "different-request"
				case "observe_failure":
					return a, errors.New("synthetic unavailable")
				case "over_cap":
					a.State = "lane_review_v1"
					a.Actual = 90
				case "changed_actual":
					a.Actual = 23
					a.AccountingEventID = e.Owner.RequestID
				}
				return a, nil
			}
			owned, err := s.observeAndSettle(t.Context(), c, info, usage)
			require.True(t, owned, "never re-enable legacy counter fallback on failure")
			require.Error(t, err)
			require.Len(t, p.calls, 1)
		})
	}
}

func TestPaidLaneAdapterUsageProof(t *testing.T) {
	for _, mode := range []string{"missing_proof", "stream", "estimated", "cache", "unknown", "swapped_key", "swapped_group", "swapped_channel", "tool", "wrong_sum"} {
		t.Run(mode, func(t *testing.T) {
			s, p, c, info, usage := paidLaneAdapterFixture(t)
			switch mode {
			case "missing_proof":
				info.NativeBufferedOpenAIChatUsage = false
			case "stream":
				info.IsStream = true
			case "estimated":
				c.Set(string(constant.ContextKeyLocalCountTokens), true)
			case "cache":
				usage.PromptTokensDetails.CachedTokens = 1
			case "unknown":
				c.Set(string(constant.ContextKeyUpstreamResponseUsageUnconfirmed), true)
			case "swapped_key":
				info.TokenKey = "replacement-synthetic"
			case "swapped_group":
				info.UsingGroup = "another-group"
			case "swapped_channel":
				info.ChannelId++
			case "tool":
				info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{"search": {ToolName: "search", CallCount: 1}}}
			case "wrong_sum":
				usage.TotalTokens++
			}
			owned, err := s.observeAndSettle(t.Context(), c, info, usage)
			require.True(t, owned)
			require.Error(t, err)
			require.Empty(t, p.calls)
		})
	}
	t.Run("explicit_zero_output", func(t *testing.T) {
		s, _, c, info, usage := paidLaneAdapterFixture(t)
		usage.CompletionTokens, usage.TotalTokens = 0, 10
		actual, err := s.actualFromTerminal(c, info, usage)
		require.NoError(t, err)
		require.Equal(t, 10, actual)
	})
}

func TestPaidLaneAdapterNarrowFinalBody(t *testing.T) {
	for _, body := range []string{
		strings.Replace(paidLaneTestBody, `"max_tokens":10`, `"max_tokens":10,"tools":[]`, 1),
		strings.Replace(paidLaneTestBody, `"max_tokens":10`, `"max_tokens":10,"max_tokens":20`, 1),
		strings.Replace(paidLaneTestBody, `"max_tokens":10`, `"max_tokens":10,"max_completion_tokens":10`, 1),
		strings.Replace(paidLaneTestBody, `"max_tokens":10`, `"max_tokens":9`, 1),
		strings.Replace(paidLaneTestBody, `"max_tokens":10`, `"max_tokens":10,"stream":true`, 1),
		strings.Replace(paidLaneTestBody, `"content":"synthetic"`, `"content":null`, 1),
		strings.Replace(paidLaneTestBody, `"content":"synthetic"`, `"content":"synthetic","tool_calls":[]`, 1),
		strings.Replace(paidLaneTestBody, `"content":"synthetic"`, `"content":"synthetic","content":"replacement"`, 1),
		paidLaneTestBody + `{}`,
	} {
		require.Error(t, validatePaidLaneOutbound([]byte(body), "test-model", 10), body)
	}
	require.NoError(t, validatePaidLaneOutbound([]byte(paidLaneTestBody), "test-model", 10))
	s, p, _, _, _ := paidLaneAdapterFixture(t)
	allowed, err := s.dispatch(t.Context(), []byte(paidLaneTestBody+" "))
	require.Error(t, err)
	require.False(t, allowed)
	require.Empty(t, p.calls, "do not dispatch changed bytes even if semantically similar")
}

func TestPaidLaneAdapterNoUnknownRefund(t *testing.T) {
	s, p, _, _, _ := paidLaneAdapterFixture(t)
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		if e.Action == "never_dispatched_refund" {
			return paidLaneOwnerAck{}, errors.New("stored owner already dispatched")
		}
		return paidLaneOwnerAck{Owner: e.Owner, State: "lane_unknown_v1"}, nil
	}
	require.NoError(t, s.retainUnknown(t.Context()))
	require.Error(t, s.releaseNeverDispatched(t.Context()), "persisted owner, not local flag, rejects refund")
	q := s.quote
	q.ModelRatio = math.NaN()
	_, err := q.digest()
	require.Error(t, err)
	q = s.quote
	q.OutboundDigest = [sha256.Size]byte{}
	_, err = q.digest()
	require.Error(t, err)
}

func TestPaidLaneAdapterObservationUnknownFreezesOriginalAmount(t *testing.T) {
	s, p, c, info, usage := paidLaneAdapterFixture(t)
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		return paidLaneOwnerAck{}, context.DeadlineExceeded
	}
	owned, err := s.observeAndSettle(t.Context(), c, info, usage)
	require.True(t, owned)
	require.Error(t, err)
	require.Error(t, s.releaseNeverDispatched(t.Context()))
	usage.CompletionTokens++
	usage.TotalTokens++
	owned, err = s.observeAndSettle(t.Context(), c, info, usage)
	require.True(t, owned)
	require.Error(t, err)
	require.Len(t, p.calls, 1, "frozen amount cannot be changed after unknown observation COMMIT")
}

func TestPaidLaneAdapterOverCapRecordedNoRootFallback(t *testing.T) {
	s, p, c, info, usage := paidLaneAdapterFixture(t)
	usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens = 100, 4, 104
	p.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		require.Equal(t, "observe", e.Action)
		require.Equal(t, 112, e.Actual)
		return paidLaneOwnerAck{Owner: e.Owner, State: "lane_review_v1", Actual: 112}, nil
	}
	owned, err := s.observeAndSettle(t.Context(), c, info, usage)
	require.True(t, owned)
	require.Error(t, err)
	require.Len(t, p.calls, 1, "persist observed above-cap actual, do not settle/credit/debit any root balance")
}

func TestPaidLaneQuoteCanonicalPersistenceContract(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	encoded, digest, err := paidlanequote.Canonical(paidlanequote.Quote(s.quote))
	require.NoError(t, err)
	require.Equal(t, s.owner.QuoteDigest, digest)
	require.Contains(t, string(encoded), `"version":1`)
	decoded, err := paidlanequote.Decode(encoded)
	require.NoError(t, err)
	require.Equal(t, s.quote, paidLaneTextQuote(decoded))
	q := s.quote
	q.GroupConfigVersion++
	changed, err := q.digest()
	require.NoError(t, err)
	require.NotEqual(t, digest, changed)
	q.GroupConfigVersion = 0
	_, err = q.digest()
	require.Error(t, err)
}
