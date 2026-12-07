package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func accountAdmissionServiceFixture() (*gin.Context, *relaycommon.RelayInfo, model.BillingAccountAdmissionPolicy) {
	info := &relaycommon.RelayInfo{
		UserId: 17, TokenId: 18, TokenKey: "synthetic-admission-key", RequestId: "synthetic-admission-request",
		OriginModelName: "synthetic-alias", BillingModelName: "synthetic-effective",
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
	}
	c, _ := gin.CreateTestContext(nil)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, info.RequestId))
	c.Set(common.RequestIdKey, info.RequestId)
	common.SetContextKey(c, constant.ContextKeyUserId, info.UserId)
	common.SetContextKey(c, constant.ContextKeyTokenId, info.TokenId)
	common.SetContextKey(c, constant.ContextKeyTokenKey, info.TokenKey)
	common.SetContextKey(c, constant.ContextKeyTokenUnlimited, false)
	common.SetContextKey(c, constant.ContextKeyUserSetting, info.UserSetting)
	policy := model.BillingAccountAdmissionPolicy{UserID: 17, Enabled: true, MaxPending: 2, MaxReservedQuota: 100, Revision: 3}
	return c, info, policy
}

func TestAccountAdmissionServiceSelectionIsCopiedAndOwnerBound(t *testing.T) {
	c, info, policy := accountAdmissionServiceFixture()
	selected, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
	require.NoError(t, err)
	before := *selected
	policy.Revision++
	policy.MaxReservedQuota++
	info.TokenId++
	info.TokenKey = "synthetic-replacement"
	require.Equal(t, before, *selected)
	require.Equal(t, 18, selected.authorization.TokenID)
	require.Equal(t, model.BillingTokenFingerprint("synthetic-admission-key"), selected.authorization.TokenFingerprint)
}

func TestAccountAdmissionServiceRejectsBeforeFactoryOrSQL(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*gin.Context, *relaycommon.RelayInfo, *model.BillingAccountAdmissionPolicy, *int)
	}{
		{"non-POST request", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			c.Request.Method = http.MethodGet
		}},
		{"zero quote", func(_ *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, q *int) { *q = 0 }},
		{"negative quote", func(_ *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, q *int) {
			*q = -1
		}},
		{"disabled", func(_ *gin.Context, _ *relaycommon.RelayInfo, p *model.BillingAccountAdmissionPolicy, _ *int) {
			p.Enabled = false
		}},
		{"foreign policy", func(_ *gin.Context, _ *relaycommon.RelayInfo, p *model.BillingAccountAdmissionPolicy, _ *int) {
			p.UserID++
		}},
		{"no revision", func(_ *gin.Context, _ *relaycommon.RelayInfo, p *model.BillingAccountAdmissionPolicy, _ *int) {
			p.Revision = 0
		}},
		{"fallback preference", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.UserSetting.BillingPreference = "wallet_first"
		}},
		{"subscription", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.UserSetting.BillingPreference = "subscription_only"
		}},
		{"playground", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.IsPlayground = true
		}},
		{"realtime", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.RelayFormat = types.RelayFormatOpenAIRealtime
		}},
		{"task", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
		}},
		{"free quote", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.PriceData.FreeModel = true
		}},
		{"clamped quote", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.QuotaClamp = &common.QuotaClamp{}
		}},
		{"no billing model", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.OriginModelName, i.BillingModelName = "", ""
		}},
		{"auth setting changed", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_first"})
		}},
		{"replaced key", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.TokenKey = "synthetic-other-key"
		}},
		{"foreign key", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.TokenId++
		}},
		{"broadened key", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.TokenUnlimited = true
		}},
		{"foreign user", func(_ *gin.Context, i *relaycommon.RelayInfo, p *model.BillingAccountAdmissionPolicy, _ *int) {
			i.UserId++
			p.UserID++
		}},
		{"existing session", func(_ *gin.Context, i *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			i.Billing = &rejectedReservationStub{}
		}},
		{"different request context", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, "different"))
		}},
		{"different gin request", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			c.Set(common.RequestIdKey, "different")
		}},
		{"cancelled", func(c *gin.Context, _ *relaycommon.RelayInfo, _ *model.BillingAccountAdmissionPolicy, _ *int) {
			ctx, cancel := context.WithCancel(c.Request.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, policy := accountAdmissionServiceFixture()
			q := 20
			tc.edit(c, info, &policy, &q)
			session, apiErr := newBillingSessionWithAccountAdmission(c, info, q, policy)
			require.Nil(t, session)
			require.NotNil(t, apiErr)
			require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
			require.ErrorIs(t, apiErr, model.ErrBillingAccountAdmissionUnavailable)
			require.True(t, types.IsSkipRetryError(apiErr))
			require.NotEqual(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
			require.False(t, subscriptionPreConsumeAllowsWalletFallback(apiErr))
		})
	}
}

func TestAccountAdmissionTypedErrorsNeverAuthorizeFallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cause  error
		status int
	}{
		{"limit", model.ErrBillingAccountAdmissionLimit, http.StatusTooManyRequests},
		{"unavailable", model.ErrBillingAccountAdmissionUnavailable, http.StatusServiceUnavailable},
		{"ambiguous", errors.Join(model.ErrBillingAccountAdmissionLimit, model.ErrBillingAccountAdmissionUnavailable), http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := accountAdmissionServiceFixture()
			cause := fmt.Errorf("synthetic-private-database-detail: %w", tc.cause)
			// Even a declared error cannot relabel an admission error as quota.
			declared := types.NewErrorWithStatusCode(cause, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
			for _, apiErr := range []*types.NewAPIError{
				billingAccountAdmissionReservationError(c, cause),
				billingReservationRetryError(c, declared),
			} {
				require.Equal(t, tc.status, apiErr.StatusCode)
				require.True(t, types.IsSkipRetryError(apiErr))
				require.NotEqual(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
				require.False(t, subscriptionPreConsumeAllowsWalletFallback(apiErr))
				require.ErrorIs(t, apiErr, tc.cause)
				require.NotContains(t, apiErr.ToOpenAIError().Message, "synthetic-private")
				require.NotContains(t, apiErr.ToClaudeError().Message, "synthetic-private")
			}
		})
	}
}

func TestAccountAdmissionOriginalKeyAndOwnerCannotBeReplaced(t *testing.T) {
	for _, mutate := range []func(*relaycommon.RelayInfo){
		func(i *relaycommon.RelayInfo) { i.UserId++ },
		func(i *relaycommon.RelayInfo) { i.TokenId++ },
		func(i *relaycommon.RelayInfo) { i.TokenKey = "synthetic-replacement" },
		func(i *relaycommon.RelayInfo) { i.RequestId += "-other" },
		func(i *relaycommon.RelayInfo) { i.TokenUnlimited = true },
		func(i *relaycommon.RelayInfo) { i.BillingModelName = "synthetic-repriced" },
	} {
		c, info, policy := accountAdmissionServiceFixture()
		selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
		require.NoError(t, err)
		pin := selection.authorization
		request, err := selection.walletFactoryRequest([]string{"reward", "paid"})
		require.NoError(t, err)
		funding, proof, err := createAccountAdmissionWallet(request)
		require.NoError(t, err)
		selection.fundingProof = proof
		s := &BillingSession{
			relayInfo: info, accountAdmission: selection, billingIdentity: &pin,
			funding: funding,
		}
		require.NoError(t, s.validateBillingAccountAdmissionSelection())
		mutate(info)
		require.ErrorIs(t, s.validateBillingAccountAdmissionSelection(), model.ErrBillingAccountAdmissionUnavailable)
		require.Equal(t, selection.authorization, *s.billingIdentity)
		require.Zero(t, s.preConsumedQuota)
	}
}

func TestAccountAdmissionWalletResultUsesOnlyOriginalHeldReceipt(t *testing.T) {
	r := model.BillingFinalization{RequestID: "held-original", UserID: 17, TokenID: 18,
		Source: BillingSourceWallet, SourceHeld: 20, PreConsumed: 20, Paid: 5, Bonus: 7, Reward: 8}
	got := billingReservationResultFromReceipt(r)
	require.True(t, got.ReceiptKnown)
	require.Equal(t, 20, got.SourceHeld)
	require.Zero(t, got.SourceID)
	require.Zero(t, got.SourcePeriod)
	require.False(t, got.Replayed)
	require.Len(t, got.OutstandingShares, 3)
	total := 0
	for _, share := range got.OutstandingShares {
		total += share.Amount
	}
	require.Equal(t, 20, total)
	got.OutstandingShares[0].Amount = 999
	require.Equal(t, 20, billingReservationResultFromReceipt(r).SourceHeld)
	require.Equal(t, 5, r.Paid)
}

func TestAccountAdmissionRequiresExactInstalledCompositionProof(t *testing.T) {
	c, info, policy := accountAdmissionServiceFixture()
	selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
	require.NoError(t, err)
	request, err := selection.walletFactoryRequest([]string{"reward", "paid"})
	require.NoError(t, err)
	funding, proof, err := createAccountAdmissionWallet(request)
	require.NoError(t, err)
	pin := selection.authorization
	s := &BillingSession{relayInfo: info, funding: funding, billingIdentity: &pin, accountAdmission: selection}
	require.ErrorIs(t, s.validateBillingAccountAdmissionSelection(), model.ErrBillingAccountAdmissionUnavailable)
	selection.fundingProof = proof
	require.NoError(t, s.validateBillingAccountAdmissionSelection())
	require.ErrorIs(t, s.reserveDurableLocked(21, true), model.ErrBillingAccountAdmissionUnavailable)
	pin.RequestID += "-foreign"
	require.ErrorIs(t, s.resolveReservationLocked(), model.ErrBillingAccountAdmissionUnavailable)
	pin = selection.authorization
	replacement, err := createFundingSource(moneyport.SourceWallet, request)
	require.NoError(t, err)
	s.funding = replacement
	require.ErrorIs(t, s.validateBillingAccountAdmissionSelection(), model.ErrBillingAccountAdmissionUnavailable)
	require.ErrorIs(t, s.reserveDurableLocked(25, false), model.ErrBillingAccountAdmissionUnavailable)
	require.ErrorIs(t, s.resolveReservationLocked(), model.ErrBillingAccountAdmissionUnavailable)
	s.funding = funding
	selection.fundingProof = &moneyport.WalletAdmissionProof{}
	require.ErrorIs(t, s.validateBillingAccountAdmissionSelection(), model.ErrBillingAccountAdmissionUnavailable)
}

func TestAccountAdmissionBuildsFactoryRequestOnlyFromFrozenAuthorization(t *testing.T) {
	c, info, policy := accountAdmissionServiceFixture()
	selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
	require.NoError(t, err)
	info.UserId++
	info.RequestId = "replacement"
	info.BillingModelName = "replacement"
	order := []string{"bonus", "reward", "paid"}
	request, err := selection.walletFactoryRequest(order)
	require.NoError(t, err)
	order[0] = "replacement"
	require.Equal(t, moneyport.FactoryRequest{
		UserID: 17, RequestID: "synthetic-admission-request",
		BillingModel: "synthetic-effective", Amount: 20, AccountOrder: []string{"bonus", "reward", "paid"},
	}, request)
	for _, invalid := range [][]string{nil, {"paid"}, {"paid", "reward"}, {"reward", "reward", "paid"}, {"bonus", "paid", "reward"}} {
		_, err := selection.walletFactoryRequest(invalid)
		require.ErrorIs(t, err, model.ErrBillingAccountAdmissionUnavailable)
	}
}

func TestAccountAdmissionInitialReadbackDoesNotBecomeFreshHold(t *testing.T) {
	for _, attempt := range []model.BillingReservationAttempt{
		{}, {Applied: true}, {FreshInitialPrepared: true},
	} {
		require.ErrorIs(t, requireFreshAccountAdmissionInitialReceipt(attempt), model.ErrBillingAccountAdmissionUnavailable)
	}
	require.NoError(t, requireFreshAccountAdmissionInitialReceipt(model.BillingReservationAttempt{Applied: true, FreshInitialPrepared: true}))
}

func TestAccountAdmissionInitialHoldSuppliesQuotaReminderBalance(t *testing.T) {
	for _, after := range []int{0, 950, common.MaxWalletQuota - 50} {
		result := moneyport.SettlementResult{ReceiptKnown: true, SourceHeld: 50, TotalAfter: after}
		before, err := accountAdmissionInitialQuotaBefore(result, 50)
		require.NoError(t, err)
		require.Equal(t, after+50, before)
	}
	for _, bad := range []moneyport.SettlementResult{
		{ReceiptKnown: false, SourceHeld: 50, TotalAfter: 950},
		{ReceiptKnown: true, Replayed: true, SourceHeld: 50, TotalAfter: 950},
		{ReceiptKnown: true, SourceHeld: 49, TotalAfter: 950},
		{ReceiptKnown: true, SourceHeld: 50, TotalAfter: -1},
		{ReceiptKnown: true, SourceHeld: 50, TotalAfter: common.MaxWalletQuota - 49},
	} {
		before, err := accountAdmissionInitialQuotaBefore(bad, 50)
		require.ErrorIs(t, err, model.ErrBillingAccountAdmissionUnavailable)
		require.Zero(t, before)
	}
}
