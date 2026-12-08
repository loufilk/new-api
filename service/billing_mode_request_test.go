package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func billingModeRequestContext(t *testing.T, mode string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: mode, Generation: 11})
	require.NoError(t, err)
	c.Request = c.Request.WithContext(ctx)
	return c
}

func TestBillingModeStrictStreamKeepsUnconfirmedUsageGuard(t *testing.T) {
	previous := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(previous)) })
	for _, scenario := range []string{"missing", "estimated", "incomplete", "unconfirmed"} {
		t.Run(scenario, func(t *testing.T) {
			c := billingModeRequestContext(t, common.BillingModeStrict)
			info := &relaycommon.RelayInfo{OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce"}, Billing: &outputReservationStub{held: 80}}
			info.RequestBillingMode(c)
			require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
			usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30}
			switch scenario {
			case "missing":
				usage = nil
			case "estimated":
				usage.BillingUsage = &dto.BillingUsage{Estimated: true}
			case "incomplete":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
			case "unconfirmed":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed, true)
			}
			guardTextReservationUsage(c, info, usage)
			assert.True(t, info.OutputReservation.SettlementBlocked)
			assert.Equal(t, "actual_usage_unconfirmed", info.OutputReservation.Status)
			require.Error(t, SettleBilling(c, info, 80), "changing the default cannot turn a bound into confirmed usage")
		})
	}
}

func TestBillingModeSpeedRequestKeepsEstimateAndReservationPolicy(t *testing.T) {
	previous, previousCount := common.SpeedBillingConfigSnapshot(), constant.CountToken
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previous))
		constant.CountToken = previousCount
	})
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	t.Setenv("SPEED_BILLING_EXACT_TOKEN_ESTIMATE", "false")
	constant.CountToken = true
	c := billingModeRequestContext(t, common.BillingModeSpeedFirst)
	info := &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{}}
	meta := &types.TokenCountMeta{CombineText: "abcdefgh", MessagesCount: 2, ToolsCount: 1, NameCount: 1}
	tokens, err := EstimateRequestToken(c, meta, info)
	require.NoError(t, err)
	assert.Equal(t, 19, tokens)
	outputReservationTestMode(t, "enforce")
	require.Nil(t, PrepareTextOutputReservation(c, info, meta))
	assert.Nil(t, info.OutputReservation, "a strict startup default does not impose strict reservation rules on a pinned speed request")
}

type billingModeFailedFunding struct{ streamFailureFunding }

func (*billingModeFailedFunding) Settle(int) error { return errors.New("synthetic settlement failure") }

func TestBillingModeFailedSettlementKeepsOriginalAdmissionOwner(t *testing.T) {
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			c := billingModeRequestContext(t, mode)
			ctx, cancel := context.WithCancel(c.Request.Context())
			var reasons []string
			ctx = common.WithRequestBillingUnknownMarker(ctx, func(markCtx context.Context, reason string) error {
				require.NoError(t, markCtx.Err())
				reasons = append(reasons, reason)
				return nil
			})
			c.Request = c.Request.WithContext(ctx)
			info := &relaycommon.RelayInfo{UserId: 1, RequestId: "failed-" + mode, IsPlayground: true}
			info.RequestBillingMode(c)
			session := &BillingSession{relayInfo: info, funding: &billingModeFailedFunding{}, preConsumedQuota: 10}
			if mode == common.BillingModeSpeedFirst {
				session.speed = &speedBillingSession{event: model.SpeedBillingEvent{EventID: "speed:settle:" + info.RequestId,
					RequestID: info.RequestId, UserID: info.UserId, FundingSource: BillingSourceWallet}}
				previousDB := model.DB
				model.DB = nil
				t.Cleanup(func() { model.DB = previousDB })
			}
			info.Billing = session
			cancel()
			require.Error(t, session.Settle(20))
			assert.NotEmpty(t, reasons, "failed durability cannot release the account to the other billing mode")
			assert.False(t, session.settled)
		})
	}
}

func TestBillingModeLegacyRefundKeepsOriginalAdmissionOwner(t *testing.T) {
	if runRefundFixtureChild(t) {
		return
	}
	c := billingModeRequestContext(t, common.BillingModeStrict)
	marked := false
	c.Request = c.Request.WithContext(common.WithRequestBillingUnknownMarker(c.Request.Context(), func(context.Context, string) error {
		marked = true
		return nil
	}))
	info := &relaycommon.RelayInfo{IsPlayground: true}
	info.RequestBillingMode(c)
	funding := &streamFailureFunding{outstanding: 100}
	session := &BillingSession{relayInfo: info, funding: funding, preConsumedQuota: 100, tokenConsumed: 100}
	session.Refund(c)
	assert.True(t, marked, "HTTP completion cannot release an untracked asynchronous refund")
	waitRefundCallback(t, session)
	_, refunds := funding.counts()
	assert.Equal(t, 1, refunds)
}
