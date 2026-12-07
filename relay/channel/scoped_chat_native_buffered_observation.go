package channel

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
)

// A locally qualified candidate, not a settlement/refund permit and not
// authority to send the buffered body to a client. This envelope is created
// only after the exact frozen request's owned HTTP receive with the original
// concrete one-use permit. Parsed counts from arbitrary bytes do not create it.
// No composition or ledger caller is exposed by this dormant source.
type scopedChatNativeReceivedBuffered struct {
	state *scopedChatNativeReceivedBufferedState
}

type scopedChatNativeReceivedBufferedState struct {
	attempt *scopedChatNativeAttemptState
	ingress context.Context
	permit  *service.ScopedChatDispatchPermit
	body    []byte
	usage   scopedChatNativeBufferedUsage
}

type scopedChatNativeBufferedUsage struct {
	responseDigest            [sha256.Size]byte
	prompt, completion, total int
}

func (scopedChatNativeReceivedBuffered) String() string {
	return "[scoped Chat buffered terminal candidate]"
}
func (r scopedChatNativeReceivedBuffered) GoString() string { return r.String() }
func (r scopedChatNativeReceivedBuffered) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte(r.String()))
}

// These are transport facts independent of terminal shape and ledger state.
// ResponseComplete can be true without a terminal (e.g. a complete but invalid
// native JSON body). Unknown delivery/usage never permits resend or refund.
type scopedChatNativeBufferedResult struct {
	claimAcknowledged, entered, responseComplete bool
	status                                       int
	terminal                                     *scopedChatNativeReceivedBuffered
}

func (a *scopedChatNativeAttempt) receiveBufferedWithPermit(ingress context.Context, permit *service.ScopedChatDispatchPermit) (scopedChatNativeBufferedResult, error) {
	// sendWithPermit is the sole concrete one-shot HTTP path. It performs
	// binding/claim, one request, response size/MIME/trailer/cancel checks,
	// and finishes closing the body before returning. Never substitute the
	// test-only synthetic authorization seam here or detach ingress identity.
	result, err := a.sendWithPermit(ingress, permit)
	output := scopedChatNativeBufferedResult{
		claimAcknowledged: result.ClaimAcknowledged, entered: result.Entered,
		responseComplete: result.Completed, status: result.Status,
	}
	if err != nil || permit == nil || ingress == nil || ingress.Err() != nil || a == nil || a.state == nil || a.state.expected.stream ||
		!result.ClaimAcknowledged || !result.Entered || !result.Completed || result.Status != http.StatusOK || result.response == nil || result.stream != nil {
		return output, errScopedChatNativeAttempt
	}
	body := result.response.body // transfer sole ownership, never return raw response separately
	usage, ok := inspectScopedChatNativeBufferedUsage(body, a.state.expected)
	if !ok || usage.responseDigest != result.response.digest || ingress.Err() != nil {
		return output, errScopedChatNativeAttempt
	}
	output.terminal = &scopedChatNativeReceivedBuffered{state: &scopedChatNativeReceivedBufferedState{
		attempt: a.state, ingress: ingress, permit: permit, body: body, usage: usage,
	}}
	return output, nil
}

// Strict shape only. Callers must not translate this raw inspection directly
// into ledger authority. The same bounded duplicate-rejecting JSON walk and
// plain-native usage semantics are shared with the private SSE reader. There is
// no token estimation, synthetic usage, alias resolution or weaker fallback.
func inspectScopedChatNativeBufferedUsage(body []byte, expected scopedChatNativeWireExpectation) (scopedChatNativeBufferedUsage, bool) {
	var zero scopedChatNativeBufferedUsage
	if expected.stream || expected.model == "" || expected.outputCap == 0 || expected.outputCap > uint64(common.MaxRequestTokens) ||
		len(body) == 0 || len(body) > scopedChatNativeResponseLimit || !utf8.Valid(body) {
		return zero, false
	}
	value, valid := decodeScopedChatSSEJSON(body)
	frame, object := value.(map[string]any)
	if !valid || !object || !scopedChatSSEFields(frame, "id", "object", "created", "model", "choices", "usage", "system_fingerprint", "service_tier") ||
		frame["object"] != "chat.completion" || frame["model"] != expected.model {
		return zero, false
	}
	id, idOK := frame["id"].(string)
	created, createdOK := scopedChatSSECount(frame["created"])
	if !idOK || id == "" || len(id) > 256 || !createdOK || created <= 0 {
		return zero, false
	}
	if fingerprint := frame["system_fingerprint"]; fingerprint != nil {
		text, ok := fingerprint.(string)
		if !ok || len(text) > 256 {
			return zero, false
		}
	}
	if tier := frame["service_tier"]; tier != nil && tier != "default" {
		return zero, false
	}
	choices, array := frame["choices"].([]any)
	if !array || len(choices) != 1 {
		return zero, false
	}
	choice, object := choices[0].(map[string]any)
	if !object || !scopedChatSSEFields(choice, "index", "message", "finish_reason", "logprobs") || choice["logprobs"] != nil {
		return zero, false
	}
	index, indexOK := scopedChatSSECount(choice["index"])
	if !indexOK || index != 0 || (choice["finish_reason"] != "stop" && choice["finish_reason"] != "length") {
		return zero, false
	}
	message, object := choice["message"].(map[string]any)
	if !object || !scopedChatSSEFields(message, "role", "content", "refusal", "annotations") || message["role"] != "assistant" || message["refusal"] != nil {
		return zero, false
	}
	content, text := message["content"].(string)
	if !text {
		return zero, false
	}
	if annotations := message["annotations"]; annotations != nil {
		list, array := annotations.([]any)
		if !array || len(list) != 0 {
			return zero, false
		}
	}
	usage, confirmed := scopedChatSSEUsage(frame["usage"])
	// For this narrow native text contract zero output cannot accompany
	// nonempty delivered text. Fail closed, never estimate a replacement.
	if !confirmed || uint64(usage.CompletionTokens) > expected.outputCap || (usage.CompletionTokens == 0 && len(content) != 0) {
		return zero, false
	}
	return scopedChatNativeBufferedUsage{
		responseDigest: sha256.Sum256(body),
		prompt:         usage.PromptTokens, completion: usage.CompletionTokens, total: usage.TotalTokens,
	}, true
}
