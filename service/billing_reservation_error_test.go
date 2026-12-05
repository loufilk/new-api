package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type rejectedReservationStub struct {
	relaycommon.BillingSettler // panic if preflight accidentally invokes another phase
	err                        error
	calls                      int
}

func (s *rejectedReservationStub) ReserveBeforeSubmit(int) error { s.calls++; return s.err }

func TestBillingPreDispatchReservationErrors(t *testing.T) {
	const privateDetail = "synthetic-private-driver-or-key-detail"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   types.ErrorCode
	}{
		{"revoked_or_expired", model.ErrTokenInvalid, http.StatusForbidden, types.ErrorCodeAccessDenied},
		{"key_budget", model.ErrBillingTokenInsufficient, http.StatusForbidden, types.ErrorCodePreConsumeTokenQuotaFailed},
		{"wallet_budget", moneyport.ErrWalletInsufficientBalance, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota},
		{"bonus_ineligible", ErrModelBonusNotSupported, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota},
		{"subscription_budget", model.ErrSubscriptionQuotaExceeded, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota},
		{"terminal_owner", model.ErrBillingFinalized, http.StatusForbidden, types.ErrorCodeRequestRejected},
		{"database", model.ErrDatabase, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
		{"missing_is_not_proven_revocation", gorm.ErrRecordNotFound, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
		{"db_wait", context.DeadlineExceeded, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
		{"cancel", context.Canceled, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
		{"arbitrary_text_is_not_key_evidence", errors.New("token invalid"), http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(nil)
			wrapped := fmt.Errorf("%s: %w", privateDetail, tc.err)
			hold := &rejectedReservationStub{err: wrapped}
			apiErr := PreConsumeBilling(c, 25, &relaycommon.RelayInfo{Billing: hold})
			require.NotNil(t, apiErr)
			require.Equal(t, 1, hold.calls)
			require.Equal(t, tc.status, apiErr.StatusCode)
			require.Equal(t, tc.code, apiErr.GetErrorCode())
			require.True(t, types.IsSkipRetryError(apiErr))
			require.ErrorIs(t, apiErr, tc.err)
			require.NotContains(t, apiErr.Error(), privateDetail)
			require.NotContains(t, apiErr.ToOpenAIError().Message, privateDetail)
			require.NotContains(t, apiErr.ToClaudeError().Message, privateDetail)
			initialKeyErr := billingTokenReservationError(c, wrapped)
			if errors.Is(tc.err, model.ErrTokenInvalid) || errors.Is(tc.err, model.ErrBillingTokenInsufficient) {
				require.NotNil(t, initialKeyErr)
				require.Equal(t, tc.status, initialKeyErr.StatusCode)
				require.Equal(t, tc.code, initialKeyErr.GetErrorCode())
				require.True(t, types.IsSkipRetryError(initialKeyErr))
			} else {
				require.Nil(t, initialKeyErr, "unknown/database errors must not become credential failures")
			}
		})
	}
}

func TestBillingReservationKeepsDeclaredAPIError(t *testing.T) {
	c, _ := gin.CreateTestContext(nil)
	declared := types.NewErrorWithStatusCode(errors.New("synthetic declared failure"), types.ErrorCodeRequestRejected, http.StatusConflict, types.ErrOptionWithSkipRetry())
	require.Same(t, declared, billingReservationRetryError(c, declared))
}

// Only Source and PreConsume may run in this zero-hold, alternate-funding
// contract test. Embedding the interface makes any accidental later phase fail.
type rejectedInitialFunding struct {
	moneyport.FundingSource
	err error
}

func (f *rejectedInitialFunding) Source() string       { return "synthetic_alternate" }
func (f *rejectedInitialFunding) PreConsume(int) error { return f.err }

func TestInitialReservationKeepsDeclaredAPIError(t *testing.T) {
	c, _ := gin.CreateTestContext(nil)
	declared := types.NewErrorWithStatusCode(errors.New("synthetic declared failure"), types.ErrorCodeRequestRejected, http.StatusConflict)
	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{ForcePreConsume: true},
		funding:   &rejectedInitialFunding{err: fmt.Errorf("wrapped: %w", declared)},
	}
	got := session.preConsume(c, 0)
	require.Same(t, declared, got)
	require.Equal(t, http.StatusConflict, got.StatusCode)
	require.True(t, types.IsSkipRetryError(got))
}
