package model

import (
	"context"
	"crypto/sha256"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// Source-only regression, not an executed database or COMMIT-fault test.
func TestPaidLaneV1FlowStoreHasNoDefaultCapability(t *testing.T) {
	proof := PaidLaneV1TerminalUsageProof{
		OutboundDigest:         sha256.Sum256([]byte("synthetic-outbound")),
		TerminalResponseDigest: sha256.Sum256([]byte("synthetic-terminal")),
		PromptTokens:           10, CompletionTokens: 3, TotalTokens: 13,
	}
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		receipt, fresh, err := store.MarkDispatch(context.Background(), PaidLaneV1OwnerRef{}, proof.OutboundDigest, "127.0.0.1")
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		require.False(t, fresh)
		receipt, acknowledged, err := store.Observe(context.Background(), PaidLaneV1OwnerRef{}, proof)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		require.Equal(t, PaidLaneV1TerminalUsageProof{}, acknowledged)
	}
}

func TestPaidLaneV1FlowProofPreservesFieldsWithoutPublicJSON(t *testing.T) {
	proof := PaidLaneV1TerminalUsageProof{
		OutboundDigest:         sha256.Sum256([]byte("synthetic-outbound")),
		TerminalResponseDigest: sha256.Sum256([]byte("synthetic-terminal")),
		PromptTokens:           10, CompletionTokens: 3, TotalTokens: 13,
	}
	internal := billingLaneV1TerminalUsageProof(proof)
	require.Equal(t, proof, PaidLaneV1TerminalUsageProof(internal))
	wire, err := common.Marshal(proof)
	require.NoError(t, err)
	require.JSONEq(t, `{}`, string(wire))
}

func TestPaidLaneV1FlowStoreRejectsCallerTransactionWithoutIO(t *testing.T) {
	require.False(t, common.RedisEnabled, "source fixture requires isolated non-Redis package state")
	caller := &laneV1FaultTx{}
	store := &PaidLaneV1Store{
		db:  laneV1FaultHandle(t, caller, context.Background()),
		cap: billingLaneV1LabCapability{isolatedFixture: true},
	}
	proof := PaidLaneV1TerminalUsageProof{
		OutboundDigest:         sha256.Sum256([]byte("synthetic-outbound")),
		TerminalResponseDigest: sha256.Sum256([]byte("synthetic-terminal")),
		PromptTokens:           10, CompletionTokens: 3, TotalTokens: 13,
	}
	receipt, fresh, err := store.MarkDispatch(context.Background(), PaidLaneV1OwnerRef{}, proof.OutboundDigest, "127.0.0.1")
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Equal(t, PaidLaneV1Receipt{}, receipt)
	require.False(t, fresh)
	receipt, acknowledged, err := store.Observe(context.Background(), PaidLaneV1OwnerRef{}, proof)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Equal(t, PaidLaneV1Receipt{}, receipt)
	require.Equal(t, PaidLaneV1TerminalUsageProof{}, acknowledged)
	require.Empty(t, caller.commands, "no savepoint or transaction statement before rejection")
	require.False(t, caller.committed)
	require.False(t, caller.rolledBack, "the store must not manage a caller transaction")
}
