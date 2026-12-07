package channel

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func scopedChatNativeUnsentAttempt(t *testing.T) *scopedChatNativeAttempt {
	t.Helper()
	source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{
		endpoint: url.URL{Scheme: "https", Host: "127.0.0.1:1", Path: scopedChatNativeWirePath}, roots: scopedChatNativeFixtureTLSRoots(t),
	}}
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureBody), scopedChatNativeWireExpectation{"gpt-4.1", 24, false})
	require.NoError(t, err)
	attempt, err := newScopedChatNativeAttempt(source, receipt)
	require.NoError(t, err)
	return attempt
}

func TestScopedChatNativeAttemptRejectsUnownedMalformedOrStreamingReceipt(t *testing.T) {
	source := newScopedChatNativeWireSource()
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureBody), scopedChatNativeWireExpectation{"gpt-4.1", 24, false})
	require.NoError(t, err)
	stream, err := source.prepareWire([]byte(scopedChatNativeFixtureStream), scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
	require.NoError(t, err)
	copied := *source
	for _, tc := range []struct {
		source  *scopedChatNativeWireSource
		receipt *scopedChatNativeWireReceipt
	}{
		{nil, nil}, {nil, receipt}, {source, nil}, {source, &scopedChatNativeWireReceipt{}}, {&copied, receipt}, {source, stream},
	} {
		attempt, err := newScopedChatNativeAttempt(tc.source, tc.receipt)
		require.Nil(t, attempt)
		require.ErrorIs(t, err, errScopedChatNativeAttempt)
	}
	receipt.decoded[0] = '!'
	receipt.digest = sha256.Sum256(receipt.decoded)
	attempt, err := newScopedChatNativeAttempt(source, receipt)
	require.Nil(t, attempt)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
}

func TestScopedChatNativeAttemptRejectsUnboundedOrCanceledBeforeAuthorization(t *testing.T) {
	canceled, cancel := context.WithTimeout(context.Background(), time.Second)
	cancel()
	expired, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()
	tooLong, later := context.WithTimeout(context.Background(), scopedChatNativeAttemptLimit+time.Minute)
	defer later()
	for _, ctx := range []context.Context{nil, context.Background(), canceled, expired, tooLong} {
		calls := 0
		result, err := scopedChatNativeUnsentAttempt(t).send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error {
			calls++
			return errors.New("synthetic refusal")
		})
		require.ErrorIs(t, err, errScopedChatNativeAttempt)
		require.Zero(t, calls)
		require.Zero(t, result)
	}
}

func TestScopedChatNativeAttemptRefusalConsumesSharedWrapperWithoutIOMutation(t *testing.T) {
	attempt := scopedChatNativeUnsentAttempt(t)
	copied := *attempt
	calls := 0
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	authorize := func(_ context.Context, binding scopedChatNativeDispatchBinding) error {
		calls++
		require.Equal(t, "POST", binding.method)
		require.Equal(t, "https://127.0.0.1:1/v1/chat/completions", binding.target)
		require.Equal(t, sha256.Sum256([]byte(scopedChatNativeFixtureBody)), binding.body)
		return errors.New("synthetic durable claim not acknowledged")
	}
	result, err := attempt.send(ctx, authorize)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Zero(t, result)
	result, err = copied.send(ctx, authorize)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Zero(t, result)
	require.Equal(t, 1, calls)
}

func TestScopedChatNativeAttemptConcreteZeroPermitCannotAuthorize(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, permit := range []*service.ScopedChatDispatchPermit{nil, {}} {
		result, err := scopedChatNativeUnsentAttempt(t).sendWithPermit(ctx, permit)
		require.ErrorIs(t, err, errScopedChatNativeAttempt)
		require.Zero(t, result)
	}
}

func TestScopedChatNativeAttemptCancellationAfterClaimDoesNotPretendUnclaimed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := scopedChatNativeUnsentAttempt(t).send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { cancel(); return nil })
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.True(t, result.ClaimAcknowledged)
	require.False(t, result.Entered)
	require.False(t, result.Completed)
	require.Nil(t, result.response)
}

func TestScopedChatNativeStreamAttemptRequiresExplicitUsageAndOwnMode(t *testing.T) {
	source := newScopedChatNativeWireSource()
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureStream), scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
	require.NoError(t, err)
	attempt, err := newScopedChatNativeStreamAttempt(source, receipt)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	calls := 0
	result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { calls++; return nil })
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Zero(t, calls)
	require.Zero(t, result)
	withoutUsage := strings.Replace(scopedChatNativeFixtureStream, `,"stream_options":{"include_usage":true}`, "", 1)
	receipt, err = source.prepareWire([]byte(withoutUsage), scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
	require.NoError(t, err)
	attempt, err = newScopedChatNativeStreamAttempt(source, receipt)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Nil(t, attempt)
}
