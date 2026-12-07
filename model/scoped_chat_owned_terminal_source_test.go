package model

import (
	"context"
	"crypto/sha256"
	"embed"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

//go:embed scoped_chat_owned_terminal.go scoped_chat_dispatch.go
var scopedChatTerminalProofFiles embed.FS

func TestScopedChatOwnedTerminalRejectsZeroForeignAndDuplicate(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	row, err := prepareScopedChatClaim(in)
	require.NoError(t, err)
	own := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: store, receiver: ack.receiver, owner: in.Owner, row: row}}
	_, ok := (&scopedChatOwnedTerminal{}).take(ctx, store, own)
	require.False(t, ok)
	require.NoError(t, own.Consume(ctx, in.Quote.OutboundDigest, in.TargetDigest))
	actor := own.state.terminalActor.Load()
	require.NotNil(t, actor)
	fixture := &scopedChatOwnedTerminal{actor: actor, usage: scopedChatTerminalUsage{
		ResponseDigest: sha256.Sum256([]byte("synthetic-not-a-received-response")), PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7,
	}}
	foreignCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, ok = fixture.take(foreignCtx, store, own)
	require.False(t, ok)
	foreignClaim := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: store, receiver: ack.receiver, owner: in.Owner, row: row}}
	_, ok = fixture.take(ctx, store, foreignClaim)
	require.False(t, ok, "equal wire, owner and request alone cannot transfer a terminal actor")
	require.False(t, actor.taken.Load())
	usage, ok := fixture.take(ctx, store, own)
	require.True(t, ok)
	require.Equal(t, fixture.usage, usage)
	copied := *fixture
	_, ok = copied.take(ctx, store, own)
	require.False(t, ok, "copied envelope shares the same one-use actor")
}

func TestScopedChatTerminalBoundaryHasNoExportedWriterOrProductionMint(t *testing.T) {
	for _, value := range []any{(*ScopedChatClaimStore)(nil), (*ScopedChatCommittedClaim)(nil), (*scopedChatOwnedTerminal)(nil), (*scopedChatTerminalActor)(nil)} {
		typ := reflect.TypeOf(value)
		_, publicScalarObserve := typ.MethodByName("Observe")
		require.False(t, publicScalarObserve, "no externally callable observation path")
	}
	for _, name := range []string{"scoped_chat_owned_terminal.go", "scoped_chat_dispatch.go"} {
		raw, err := scopedChatTerminalProofFiles.ReadFile(name)
		require.NoError(t, err)
		parsed, err := parser.ParseFile(token.NewFileSet(), name, raw, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CompositeLit:
				if ident, ok := x.Type.(*ast.Ident); ok {
					require.NotEqual(t, "scopedChatOwnedTerminal", ident.Name, "no runtime terminal mint")
				}
			case *ast.FuncDecl:
				if x.Name.IsExported() && x.Type.Results != nil {
					ast.Inspect(x.Type.Results, func(result ast.Node) bool {
						if ident, ok := result.(*ast.Ident); ok {
							require.NotContains(t, []string{"scopedChatOwnedTerminal", "scopedChatTerminalActor"}, ident.Name, "private actor/envelope cannot be returned to a caller")
						}
						return true
					})
				}
			}
			return true
		})
	}
}
