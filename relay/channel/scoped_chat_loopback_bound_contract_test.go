//go:build newapi_scoped_chat_transport_qa

package channel

import (
	"bytes"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/stretchr/testify/require"
)

const scopedChatLoopbackBufferedFixtureBody = `{"model":"newapi-loopback-text-v1","messages":[{"role":"user","content":"fixture text"}],"max_completion_tokens":12}`
const scopedChatLoopbackSSEFixtureBody = `{"model":"newapi-loopback-text-v1","messages":[{"role":"user","content":"fixture text"}],"max_completion_tokens":12,"stream":true,"stream_options":{"include_usage":true}}`

func TestScopedChatLoopbackContractMatchesNativeTerminalInBothModes(t *testing.T) {
	for _, tc := range []struct {
		name, raw, accept string
		stream            bool
	}{
		{"buffered", scopedChatLoopbackBufferedFixtureBody, "application/json", false},
		{"SSE", scopedChatLoopbackSSEFixtureBody, "text/event-stream", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := sha256.Sum256([]byte("source-regression placeholder owner; NOT a financial receipt"))
			body := []byte(tc.raw)
			fixture := newScopedChatLoopbackFixture(t, body, "isolated-registered-request", owner)
			const prompt = len("fixture-v1:<user>") + len("fixture text") + len("</user><assistant>")
			const output = 12
			const wantHold = (prompt + 2*output + 1) / 2
			bound, err := paidlanebound.MinimumHold(fixture.scope, fixture.quote, body, fixture.verify)
			require.NoError(t, err)
			require.Equal(t, wantHold, bound)
			require.ErrorIs(t, paidlanebound.CheckHold(bound-1, fixture.scope, fixture.quote, body, fixture.verify), paidlanebound.ErrInsufficientHold)
			require.NoError(t, paidlanebound.CheckHold(bound, fixture.scope, fixture.quote, body, fixture.verify))
			require.Zero(t, fixture.mock.received.Load(), "verifying a contract does not send or authorize a request")

			// Invoke the actual test-handler implementation in memory; this is
			// not a pretend business permit or an original-ledger dispatch proof.
			input := httptest.NewRequest(http.MethodPost, fixture.server.URL+scopedChatNativeWirePath, bytes.NewReader(body))
			input.Header.Set("Content-Type", "application/json")
			input.Header.Set("Accept", tc.accept)
			out := httptest.NewRecorder()
			fixture.mock.ServeHTTP(out, input)
			require.Equal(t, http.StatusOK, out.Code)
			require.Equal(t, tc.accept, out.Header().Get("Content-Type"))
			require.Equal(t, int64(1), fixture.mock.received.Load())
			require.Equal(t, int64(1), fixture.mock.billable.Load())
			wire := scopedChatNativeWireExpectation{scopedChatLoopbackModel, output, tc.stream}
			if tc.stream {
				got, err := inspectScopedChatNativeSSE(out.Body.Bytes(), wire)
				require.NoError(t, err)
				require.Equal(t, prompt, got.prompt)
				require.Equal(t, output, got.completion)
				require.Equal(t, prompt+output, got.total)
			} else {
				got, ok := inspectScopedChatNativeBufferedUsage(out.Body.Bytes(), wire)
				require.True(t, ok)
				require.Equal(t, prompt, got.prompt)
				require.Equal(t, output, got.completion)
				require.Equal(t, prompt+output, got.total)
			}
		})
	}
}

func TestScopedChatLoopbackContractPinsRequestPolicyQuoteBytesAndUniqueTLSEndpoint(t *testing.T) {
	owner := sha256.Sum256([]byte("source-regression placeholder owner; NOT a financial receipt"))
	body := []byte(scopedChatLoopbackBufferedFixtureBody)
	first := newScopedChatLoopbackFixture(t, body, "isolated-registered-request", owner)
	second := newScopedChatLoopbackFixture(t, body, "isolated-registered-request", owner)
	require.NotEqual(t, first.server.Certificate().Raw, second.server.Certificate().Raw)
	require.NotEqual(t, first.scope.RouteAccountCommitment, second.scope.RouteAccountCommitment)
	require.Equal(t, first.scope.BillingPolicyCommitment, second.scope.BillingPolicyCommitment)
	for _, mutate := range []func(*paidlanebound.Scope){
		func(s *paidlanebound.Scope) { s.RequestID += "-different" },
		func(s *paidlanebound.Scope) { s.OwnerCommitment[0] ^= 1 },
		func(s *paidlanebound.Scope) { s.BillingPolicyCommitment[0] ^= 1 },
		func(s *paidlanebound.Scope) { s.RouteAccountCommitment = second.scope.RouteAccountCommitment },
	} {
		scope := first.scope
		mutate(&scope)
		got, err := paidlanebound.MinimumHold(scope, first.quote, body, first.verify)
		require.ErrorIs(t, err, paidlanebound.ErrUnproven)
		require.Zero(t, got)
	}
	wrongPrice := first.quote
	wrongPrice.ModelRatio += 0.25
	got, err := paidlanebound.MinimumHold(first.scope, wrongPrice, body, first.verify)
	require.ErrorIs(t, err, paidlanebound.ErrUnproven)
	require.Zero(t, got)
	wrongCap := first.quote
	wrongCap.OutputLimit++
	got, err = paidlanebound.MinimumHold(first.scope, wrongCap, body, first.verify)
	require.ErrorIs(t, err, paidlanebound.ErrUnproven)
	require.Zero(t, got)
	body = append(body, ' ')
	changedHash := first.quote
	changedHash.OutboundDigest = sha256.Sum256(body)
	got, err = paidlanebound.MinimumHold(first.scope, changedHash, body, first.verify)
	require.ErrorIs(t, err, paidlanebound.ErrUnproven)
	require.Zero(t, got)
	require.Zero(t, first.mock.received.Load())
	require.Zero(t, second.mock.received.Load())
}

func TestScopedChatLoopbackContractRefusesAnythingOutsideFiniteGrammar(t *testing.T) {
	fixture := scopedChatLoopbackSSEFixtureBody
	for _, test := range []struct{ name, raw string }{
		{"wrong model", strings.Replace(fixture, scopedChatLoopbackModel, "another-model", 1)},
		{"input too long", strings.Replace(fixture, "fixture text", strings.Repeat("x", scopedChatLoopbackMaxPrompt+1), 1)},
		{"non-ASCII decoded prompt", strings.Replace(fixture, "fixture text", `\u4e00`, 1)},
		{"system role", strings.Replace(fixture, `"user"`, `"system"`, 1)},
		{"history", strings.Replace(fixture, `"fixture text"}]`, `"fixture text"},{"role":"assistant","content":"x"}]`, 1)},
		{"multimodal", strings.Replace(fixture, `"fixture text"`, `[{}]`, 1)},
		{"zero cap", strings.Replace(fixture, `:12,`, `:0,`, 1)},
		{"larger cap", strings.Replace(fixture, `:12,`, `:33,`, 1)},
		{"decimal cap", strings.Replace(fixture, `:12,`, `:12.0,`, 1)},
		{"missing cap", strings.Replace(fixture, `"max_completion_tokens":12,`, ``, 1)},
		{"alternate control", strings.Replace(fixture, `max_completion_tokens`, `max_tokens`, 1)},
		{"missing stream usage", strings.Replace(fixture, `,"stream_options":{"include_usage":true}`, ``, 1)},
		{"no usage", strings.Replace(fixture, `"include_usage":true`, `"include_usage":false`, 1)},
		{"server context", strings.Replace(fixture, `"stream":true`, `"previous_response_id":"fixture-history","stream":true`, 1)},
		{"pricing control", strings.Replace(fixture, `"stream":true`, `"service_tier":"auto","stream":true`, 1)},
		{"nontext helper", strings.Replace(fixture, `"stream":true`, `"tools":[],"stream":true`, 1)},
		{"body too long", fixture + strings.Repeat(" ", scopedChatLoopbackMaxBody)},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NotEqual(t, fixture, test.raw)
			got, ok := parseScopedChatLoopbackWire([]byte(test.raw))
			require.False(t, ok)
			require.Zero(t, got)
		})
	}
	// The bound counts decoded prompt units, not JSON bytes or a caller estimate.
	plain, ok := parseScopedChatLoopbackWire([]byte(fixture))
	require.True(t, ok)
	escaped, ok := parseScopedChatLoopbackWire([]byte(strings.Replace(fixture, "fixture text", `\u0066ixture text`, 1)))
	require.True(t, ok)
	require.Equal(t, plain.inputUnits(), escaped.inputUnits())
	require.Equal(t, plain.outputCeiling(), escaped.outputCeiling())
}
