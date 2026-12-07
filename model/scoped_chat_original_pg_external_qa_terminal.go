//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"crypto/sha256"

	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
)

// This bridge exists ONLY in explicitly selected QA binaries. It accepts the
// opaque result of the fixed, owned QA transport, not caller bytes/counts or a
// general provider. Production channel/service issuers remain unwired.
func scopedOriginalQAOwnedTerminal(ctx context.Context, plan *scopedchatmockqa.Plan, claim *ScopedChatCommittedClaim, terminal *scopedchatmockqa.Terminal) *scopedChatOwnedTerminal {
	if claim == nil || claim.state == nil || claim.state.receiver == nil || !claim.state.receiver.sameInvocation(ctx) ||
		!claim.state.consumed.Load() {
		return nil
	}
	actor := claim.state.terminalActor.Load()
	if actor == nil || actor.claim != claim.state || actor.taken.Load() {
		return nil
	}
	digest, prompt, completion, ok := terminal.Take(ctx, plan, claim)
	if !ok || digest == ([sha256.Size]byte{}) {
		return nil
	}
	return &scopedChatOwnedTerminal{actor: actor, usage: scopedChatTerminalUsage{ResponseDigest: digest, PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion}}
}
