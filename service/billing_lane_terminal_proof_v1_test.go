package service

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

const paidLaneTerminalWire = `{"id":"synthetic","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"synthetic"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`

func takenPaidLaneDispatchFixture(t *testing.T, claim bool) paidLaneDispatchInput {
	t.Helper()
	owner, quote, r := paidLaneDispatchProofFixture(t)
	g, err := newPaidLaneDispatchGate(func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error) {
		return r, true, nil
	}, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
	require.NoError(t, err)
	ticket, err := g.authorize(t.Context())
	require.NoError(t, err)
	input, err := ticket.take(t.Context())
	require.NoError(t, err)
	if claim {
		require.NoError(t, input.claimEnqueue(t.Context()))
	}
	return input
}

func TestSealedTerminalProofBindsOriginalAttemptAndWire(t *testing.T) {
	input := takenPaidLaneDispatchFixture(t, true)
	copied := input
	wire := []byte(" " + paidLaneTerminalWire + "\n")
	e, err := capturePaidLaneTerminalUsage(t.Context(), input, http.StatusOK, wire, nil)
	require.NoError(t, err)
	require.Equal(t, input.Owner, e.Owner)
	require.Equal(t, input.OutboundDigest, e.OutboundDigest)
	require.Equal(t, sha256.Sum256(wire), e.ResponseDigest)
	require.Equal(t, 10, e.PromptTokens)
	require.Equal(t, 4, e.CompletionTokens)
	require.Equal(t, 14, e.TotalTokens)
	_, err = capturePaidLaneTerminalUsage(t.Context(), copied, http.StatusOK, []byte(paidLaneTerminalWire), nil)
	require.Error(t, err, "copying the attempt cannot replace observed evidence")
}

func TestSealedTerminalProofRejectsUnconfirmedOrAlteredWire(t *testing.T) {
	for _, edit := range []struct{ name, old, replacement string }{
		{"duplicate_nested_count", `"prompt_tokens":10`, `"prompt_tokens":10,"prompt_tokens":1`},
		{"completion_omitted", `"completion_tokens":4,`, ""},
		{"completion_null", `"completion_tokens":4`, `"completion_tokens":null`},
		{"completion_fractional", `"completion_tokens":4`, `"completion_tokens":4.0`},
		{"completion_string", `"completion_tokens":4`, `"completion_tokens":"4"`},
		{"completion_overflow", `"completion_tokens":4`, `"completion_tokens":2147483648`},
		{"inconsistent_total", `"total_tokens":14`, `"total_tokens":13`},
		{"cache_extension", `"total_tokens":14`, `"total_tokens":14,"prompt_tokens_details":{"cached_tokens":1}`},
		{"pricing_class", `"object":"chat.completion"`, `"object":"chat.completion","service_tier":"priority"`},
		{"tool_or_nontext", `"content":"synthetic"`, `"content":null,"tool_calls":[{}]`},
		{"unfinished", `"finish_reason":"stop"`, `"finish_reason":null`},
		{"changed_model", `"model":"test-model"`, `"model":"other-model"`},
		{"second_json", paidLaneTerminalWire, paidLaneTerminalWire + `{}`},
	} {
		t.Run(edit.name, func(t *testing.T) {
			input := takenPaidLaneDispatchFixture(t, true)
			wire := []byte(strings.Replace(paidLaneTerminalWire, edit.old, edit.replacement, 1))
			_, err := capturePaidLaneTerminalUsage(t.Context(), input, http.StatusOK, wire, nil)
			require.Error(t, err)
			_, err = capturePaidLaneTerminalUsage(t.Context(), input, http.StatusOK, []byte(paidLaneTerminalWire), nil)
			require.Error(t, err, "failed capture cannot be replaced with a different response")
		})
	}
	for _, counts := range []struct{ completion, total string }{{"0", "10"}, {"11", "21"}} {
		input := takenPaidLaneDispatchFixture(t, true)
		wire := strings.Replace(paidLaneTerminalWire, `"completion_tokens":4`, `"completion_tokens":`+counts.completion, 1)
		wire = strings.Replace(wire, `"total_tokens":14`, `"total_tokens":`+counts.total, 1)
		_, err := capturePaidLaneTerminalUsage(t.Context(), input, http.StatusOK, []byte(wire), nil)
		require.NoError(t, err, "explicit zero or above-output-cap usage remains evidence; pricing/review belongs to model")
	}
}

func TestSealedTerminalProofRequiresClaimAndCompleteRead(t *testing.T) {
	for _, kind := range []string{"lookup_no_ticket", "ticket_only", "wrong_binding", "changed_outbound", "partial_read", "status_error", "canceled", "over_limit"} {
		t.Run(kind, func(t *testing.T) {
			input := takenPaidLaneDispatchFixture(t, kind != "ticket_only")
			sample := []byte(paidLaneTerminalWire)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			status := http.StatusOK
			var readErr error
			switch kind {
			case "lookup_no_ticket":
				input.attempt = nil
			case "wrong_binding":
				input.Owner.TokenRevision++
			case "changed_outbound":
				input.Body = append(input.Body, ' ')
			case "partial_read":
				readErr = io.ErrUnexpectedEOF // bytes may already look like complete JSON
			case "status_error":
				status = http.StatusBadGateway
			case "canceled":
				cancel()
			case "over_limit":
				sample = append([]byte(strings.Repeat(" ", maxPaidLaneTerminalResponseBytes)), sample...)
			}
			got, err := capturePaidLaneTerminalUsage(ctx, input, status, sample, readErr)
			require.Error(t, err)
			require.Empty(t, got)
		})
	}
}

func TestSealedTerminalProofCannotReplaceCanceledOriginalLifecycle(t *testing.T) {
	for _, stage := range []string{"authorize", "take"} {
		t.Run(stage, func(t *testing.T) {
			owner, quote, receipt := paidLaneDispatchProofFixture(t)
			gate, err := newPaidLaneDispatchGate(func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error) {
				return receipt, true, nil
			}, owner, quote, []byte(paidLaneTestBody), "192.0.2.1")
			require.NoError(t, err)
			authCtx, cancelAuth := context.WithCancel(t.Context())
			defer cancelAuth()
			ticket, err := gate.authorize(authCtx)
			require.NoError(t, err)
			takeCtx, cancelTake := context.WithCancel(t.Context())
			defer cancelTake()
			input, err := ticket.take(takeCtx)
			require.NoError(t, err)
			require.NoError(t, input.claimEnqueue(t.Context()))
			if stage == "authorize" {
				cancelAuth()
			} else {
				cancelTake()
			}
			proof, err := capturePaidLaneTerminalUsage(context.Background(), input, http.StatusOK, []byte(paidLaneTerminalWire), nil)
			require.Error(t, err, "a replacement context must not revive a canceled live attempt")
			require.Empty(t, proof)
		})
	}
}
