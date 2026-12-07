package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const syntheticScopedChatHoldRequestID = "synthetic-hold-ack"

func scopedChatHoldIngressFixture(t *testing.T, run func(*gin.Context)) {
	t.Helper()
	scopedChatReceiptFixture(t, receiptChatBody, func(c *gin.Context) {
		c.Set(common.RequestIdKey, syntheticScopedChatHoldRequestID)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, syntheticScopedChatHoldRequestID))
		run(c)
	})
}

// Structural, non-DB fixture only: the real writer's committed-state,
// transaction nesting, concurrent duplicate and lost ACK behavior are not run.
func scopedChatHoldObservationFixture() (*relaycommon.RelayInfo, *BillingSession) {
	const target = 41
	info := &relaycommon.RelayInfo{
		RequestId: syntheticScopedChatHoldRequestID, UserId: 7, TokenId: 11, TokenKey: "synthetic-original-key",
		RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions,
		ForcePreConsume: true, OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce"},
		BillingSource: BillingSourceWallet, FinalPreConsumedQuota: target,
	}
	auth := &model.BillingFinalization{RequestID: info.RequestId, UserID: 7,
		TokenID: 11, TokenFingerprint: model.BillingTokenFingerprint(info.TokenKey), Source: BillingSourceWallet}
	held := *auth
	held.State, held.Paid, held.SourceHeld, held.TokenHeld, held.PreConsumed = model.BillingHeld, target, target, target, target
	return info, &BillingSession{relayInfo: info, billingIdentity: auth, terminalReceipt: &held, preConsumedQuota: target, tokenConsumed: target}
}

func TestScopedChatInitialHoldDistinguishesAcknowledgementFromExistingReceipt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt model.BillingReservationAttempt
		want    scopedChatInitialHoldAck
	}{
		{"fresh acknowledged", model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true}, scopedChatInitialHoldFreshAck},
		{"existing acknowledged", model.BillingReservationAttempt{}, scopedChatInitialHoldExistingAck},
		{"fresh prepared not applied", model.BillingReservationAttempt{FreshInitialPrepared: true}, scopedChatInitialHoldUnavailable},
		{"applied noninitial", model.BillingReservationAttempt{Applied: true}, scopedChatInitialHoldUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedChatHoldIngressFixture(t, func(c *gin.Context) {
				pinScopedChatReceiptFixture(t, c)
				info, s := scopedChatHoldObservationFixture()
				require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41))
				s.noteScopedChatInitialHold(c, 41, tc.attempt)
				require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41), "unpublished session is invisible")
				info.Billing = s
				require.Equal(t, tc.want, readScopedChatInitialHoldAck(c, info, 41))
				require.Equal(t, tc.want, readScopedChatInitialHoldAck(c, info, 41), "observation is not consumed or dispatch authority")
				require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 42))
				if tc.want == scopedChatInitialHoldExistingAck {
					s.noteScopedChatInitialHold(c, 41, model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true})
					require.Equal(t, tc.want, readScopedChatInitialHoldAck(c, info, 41), "never promote a same-session replay")
				}
			})
		})
	}
}

func TestScopedChatInitialHoldRejectsForeignOrUncertainLocalState(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*gin.Context, *relaycommon.RelayInfo, *BillingSession)
	}{
		{"replacement receipt, identical values", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) {
			copy := *s.terminalReceipt
			s.terminalReceipt = &copy
		}},
		{"reservation may have committed", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.reservationUncertain = true }},
		{"settlement may have committed", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.settlementUncertain = true }},
		{"unknown delivery or task owner", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.taskOwned = true }},
		{"refunded", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.refunded = true }},
		{"settled", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.settled = true }},
		{"changed source hold", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.terminalReceipt.SourceHeld-- }},
		{"changed token hold", func(_ *gin.Context, _ *relaycommon.RelayInfo, s *BillingSession) { s.terminalReceipt.TokenHeld-- }},
		{"changed Key material", func(_ *gin.Context, r *relaycommon.RelayInfo, _ *BillingSession) { r.TokenKey = "different-key" }},
		{"changed usage owner", func(_ *gin.Context, r *relaycommon.RelayInfo, _ *BillingSession) { r.RequestId = "different-request" }},
		{"changed server Gin ID", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *BillingSession) {
			c.Set(common.RequestIdKey, "changed-gin-request")
		}},
		{"changed server context ID with intact lineage", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *BillingSession) {
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, "changed-context-request"))
		}},
		{"different RelayInfo pointer", func(_ *gin.Context, r *relaycommon.RelayInfo, s *BillingSession) { copy := *r; s.relayInfo = &copy }},
		{"replacement context lineage", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *BillingSession) {
			c.Request = c.Request.WithContext(context.Background())
		}},
		{"retry", func(_ *gin.Context, r *relaycommon.RelayInfo, _ *BillingSession) { r.RetryIndex = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedChatHoldIngressFixture(t, func(c *gin.Context) {
				pinScopedChatReceiptFixture(t, c)
				info, s := scopedChatHoldObservationFixture()
				s.noteScopedChatInitialHold(c, 41, model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true})
				info.Billing = s
				require.Equal(t, scopedChatInitialHoldFreshAck, readScopedChatInitialHoldAck(c, info, 41))
				tc.edit(c, info, s)
				require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41))
			})
		})
	}
}

func TestScopedChatInitialHoldDoesNotInventLegacyOrZeroEvidence(t *testing.T) {
	scopedChatHoldIngressFixture(t, func(c *gin.Context) {
		info, s := scopedChatHoldObservationFixture()
		fresh := model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true}
		s.noteScopedChatInitialHold(c, 41, fresh)
		require.Equal(t, scopedChatInitialHoldUnavailable, s.scopedChatInitialHold.ack)
		pinScopedChatReceiptFixture(t, c)
		s.noteScopedChatInitialHold(c, 0, fresh)
		require.Equal(t, scopedChatInitialHoldUnavailable, s.scopedChatInitialHold.ack)
		info.TokenUnlimited = true
		s.noteScopedChatInitialHold(c, 41, fresh)
		require.Equal(t, scopedChatInitialHoldUnavailable, s.scopedChatInitialHold.ack)
	})
}

func TestScopedChatInitialHoldExplicitlyExcludesDiagnosticMarkers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   constant.ContextKey
		value any
	}{
		{"diagnostic ID", constant.ContextKeyKeyDiagnosticTokenID, 11},
		{"malformed diagnostic ID", constant.ContextKeyKeyDiagnosticTokenID, nil},
		{"diagnostic authority callback", constant.ContextKeyKeyDiagnosticAuthority, func() bool { panic("must not invoke diagnostic callback") }},
		{"malformed diagnostic authority", constant.ContextKeyKeyDiagnosticAuthority, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh := model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true}
			t.Run("capture refuses", func(t *testing.T) {
				scopedChatHoldIngressFixture(t, func(c *gin.Context) {
					pinScopedChatReceiptFixture(t, c)
					info, s := scopedChatHoldObservationFixture()
					common.SetContextKey(c, tc.key, tc.value)
					s.noteScopedChatInitialHold(c, 41, fresh)
					info.Billing = s
					require.Equal(t, scopedChatInitialHoldUnavailable, s.scopedChatInitialHold.ack)
					require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41))
				})
			})
			t.Run("lookup refuses even with prior observation", func(t *testing.T) {
				scopedChatHoldIngressFixture(t, func(c *gin.Context) {
					pinScopedChatReceiptFixture(t, c)
					info, s := scopedChatHoldObservationFixture()
					s.noteScopedChatInitialHold(c, 41, fresh)
					info.Billing = s
					require.Equal(t, scopedChatInitialHoldFreshAck, readScopedChatInitialHoldAck(c, info, 41))
					common.SetContextKey(c, tc.key, tc.value)
					require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41))
				})
			})
		})
	}
}

func TestScopedChatInitialHoldDoesNotAcceptClientRequestIDFallback(t *testing.T) {
	scopedChatHoldIngressFixture(t, func(c *gin.Context) {
		pinScopedChatReceiptFixture(t, c)
		info, s := scopedChatHoldObservationFixture()
		c.Set(common.RequestIdKey, nil)
		c.Request.Header.Set(common.RequestIdKey, syntheticScopedChatHoldRequestID)
		s.noteScopedChatInitialHold(c, 41, model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true})
		info.Billing = s
		require.Equal(t, scopedChatInitialHoldUnavailable, s.scopedChatInitialHold.ack)
		require.Equal(t, scopedChatInitialHoldUnavailable, readScopedChatInitialHoldAck(c, info, 41))
	})
}
