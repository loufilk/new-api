package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

func TestPaidLaneV1StoreHasNoDefaultAuthorization(t *testing.T) {
	ctx := context.Background()
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		receipt, err := store.Reserve(ctx, PaidLaneV1OwnerRef{}, nil, "")
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.False(t, receipt.Committed)
		receipt, err = store.Lookup(ctx, PaidLaneV1OwnerRef{})
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.False(t, receipt.Committed)
	}
}

func TestPaidLaneV1ReceiptUsesCanonicalOriginalOwnerBeforeAnyCommitACK(t *testing.T) {
	_, owner := laneV1PlanFixture()
	quote, digest, err := paidlanequote.Canonical(paidlanequote.Quote{Version: 1, Model: "fixture-model", Group: "fixture-group",
		GroupConfigVersion: 17, ChannelID: 1, ModelRatio: 1.25, CompletionRatio: 2, GroupRatio: 1, OutputLimit: 10,
		OutboundDigest: sha256.Sum256([]byte("fixture-outbound-boundary"))})
	require.NoError(t, err)
	var formatted bytes.Buffer
	require.NoError(t, json.Indent(&formatted, quote, "", "  "))
	owner.Quote = formatted.Bytes()
	ref := PaidLaneV1OwnerRef{RequestID: owner.RequestID, LaneID: owner.LaneID, Epoch: owner.Epoch, Generation: owner.Generation,
		UserID: owner.UserID, TokenID: owner.TokenID, TokenFingerprint: owner.TokenFingerprint, TokenRevision: owner.TokenRevision,
		UserAuthVersion: owner.UserAuthVersion, UserRevision: owner.UserRevision, QuoteDigest: digest, Reserved: owner.SourceHeld}
	receipt, err := paidLaneV1ReceiptFromOwner(ref, owner, true)
	require.NoError(t, err)
	require.Equal(t, quote, receipt.Quote)
	require.True(t, receipt.Replayed)
	require.False(t, receipt.Committed, "preparing a receipt cannot acknowledge a DB transaction")
	require.Empty(t, receipt.AccountingEventID)
	ref.Reserved++
	_, err = paidLaneV1ReceiptFromOwner(ref, owner, true)
	require.ErrorIs(t, err, errBillingLaneV1Owner)
}
