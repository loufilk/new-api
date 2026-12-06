package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
)

// An isolated evidence-parser limit, not a change to ordinary requests.
const maxPaidLaneTerminalResponseBytes = 2 << 20

// Only immutable identity and aggregate evidence cross this boundary. The
// model must price from the original durable quote. Nothing here constitutes
// a settlement/counter receipt or authorizes a refund.
type paidLaneTerminalUsageEvidence struct {
	Owner                                       paidLaneOwnerRef `json:"-"`
	OutboundDigest, ResponseDigest              [sha256.Size]byte
	PromptTokens, CompletionTokens, TotalTokens int
}

// No handler calls capturePaidLaneTerminalUsage. A future trusted native
// buffered transport must supply the same claimed attempt's original upstream
// status and complete, private, unmodified read-all bytes, BEFORE token fallback
// or any response conversion. A ticket/claim is not proof the bytes were sent
// or received, and client/log/other-attempt bytes cannot confer proof. No
// independently asserted usage flag or digest is accepted, and no raw bytes
// leave this function. Failed or rejected capture leaves the original hold.
func capturePaidLaneTerminalUsage(ctx context.Context, input paidLaneDispatchInput, status int, raw []byte, readErr error) (paidLaneTerminalUsageEvidence, error) {
	var evidence paidLaneTerminalUsageEvidence
	a := input.attempt
	if a == nil || a.enqueueState.Load() != 2 || !input.matchesAttempt() || !a.terminalTaken.CompareAndSwap(false, true) ||
		ctx == nil || ctx.Err() != nil || a.authorizedCtx == nil || a.authorizedCtx.Err() != nil ||
		input.takeCtx == nil || input.takeCtx.Err() != nil || readErr != nil || status != http.StatusOK || len(raw) == 0 || len(raw) > maxPaidLaneTerminalResponseBytes {
		return evidence, errPaidLaneAdapter
	}
	wire := bytes.Clone(raw)
	outboundFields, err := paidLaneJSONFields(input.Body)
	if err != nil {
		return evidence, errPaidLaneAdapter
	}
	var sentModel string
	if common.Unmarshal(outboundFields["model"], &sentModel) != nil || sentModel == "" {
		return evidence, errPaidLaneAdapter
	}
	p, c, total, err := parsePaidLaneNativeTerminal(wire, sentModel)
	if err != nil || ctx.Err() != nil || a.authorizedCtx.Err() != nil || input.takeCtx.Err() != nil {
		return evidence, errPaidLaneAdapter
	}
	return paidLaneTerminalUsageEvidence{
		Owner: a.owner, OutboundDigest: a.outbound, ResponseDigest: sha256.Sum256(wire),
		PromptTokens: p, CompletionTokens: c, TotalTokens: total,
	}, nil
}

// Minimum unambiguous v1 text wire contract only. Duplicates, provider aliases
// mismatched with actual sent model, tool/usage extensions, cache and alternative
// pricing classes cannot silently become ordinary text evidence.
func parsePaidLaneNativeTerminal(wire []byte, sentModel string) (prompt, completion, total int, err error) {
	fields, err := paidLaneJSONFields(wire)
	if err != nil {
		return 0, 0, 0, errPaidLaneAdapter
	}
	for field := range fields {
		switch field {
		case "id", "created", "system_fingerprint", "object", "model", "choices", "usage":
		default:
			return 0, 0, 0, errPaidLaneAdapter
		}
	}
	var object, model string
	if common.Unmarshal(fields["object"], &object) != nil || object != "chat.completion" ||
		common.Unmarshal(fields["model"], &model) != nil || model == "" || model != sentModel {
		return 0, 0, 0, errPaidLaneAdapter
	}
	var choices []common.RawMessage
	if common.Unmarshal(fields["choices"], &choices) != nil || len(choices) != 1 {
		return 0, 0, 0, errPaidLaneAdapter
	}
	choice, err := paidLaneJSONFields(choices[0])
	if err != nil || len(choice) != 3 || string(choice["index"]) != "0" {
		return 0, 0, 0, errPaidLaneAdapter
	}
	var finish string
	if common.Unmarshal(choice["finish_reason"], &finish) != nil || finish != "stop" && finish != "length" {
		return 0, 0, 0, errPaidLaneAdapter
	}
	message, err := paidLaneJSONFields(choice["message"])
	if err != nil || len(message) != 2 {
		return 0, 0, 0, errPaidLaneAdapter
	}
	var role string
	// The enclosing raw JSON decoder verified syntax. Inspect the type,
	// not the text itself; never decode or retain the response content.
	content := bytes.TrimSpace(message["content"])
	if common.Unmarshal(message["role"], &role) != nil || role != "assistant" || len(content) < 2 || content[0] != '"' {
		return 0, 0, 0, errPaidLaneAdapter
	}
	usage, err := paidLaneJSONFields(fields["usage"])
	if err != nil || len(usage) != 3 {
		return 0, 0, 0, errPaidLaneAdapter
	}
	var counts [3]int64
	for i, field := range [...]string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		n, err := strconv.ParseInt(string(usage[field]), 10, 32)
		if err != nil || n < 0 {
			return 0, 0, 0, errPaidLaneAdapter
		}
		counts[i] = n
	}
	if counts[0] == 0 || counts[0]+counts[1] != counts[2] {
		return 0, 0, 0, errPaidLaneAdapter
	}
	// Model owns the over-limit/cap review path. Do not discard credible
	// observed usage merely because it cannot settle within the reserve.
	return int(counts[0]), int(counts[1]), int(counts[2]), nil
}
