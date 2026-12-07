package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

type rejectedWireAdmissionHold struct {
	relaycommon.BillingSettler // Only the final presubmit reserve may run.
	err                        error
	targets                    []int
}

func (hold *rejectedWireAdmissionHold) ReserveBeforeSubmit(quota int) error {
	hold.targets = append(hold.targets, quota)
	return hold.err
}

func TestFinalWirePreservesTypedAccountAdmissionRefusals(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	const privateDetail = "synthetic-private-final-wire-policy-detail"
	const originalHold = 200

	for _, tc := range []struct {
		name           string
		cause          error
		declaredStatus int
		status         int
		code           types.ErrorCode
		typed          bool
	}{
		{"raw verified cap", model.ErrBillingAccountAdmissionLimit, 0, http.StatusTooManyRequests, "billing_account_admission_limit", true},
		{"raw unavailable", model.ErrBillingAccountAdmissionUnavailable, 0, http.StatusServiceUnavailable, "billing_account_admission_unavailable", true},
		{"unavailable outranks declared insufficient funds", model.ErrBillingAccountAdmissionUnavailable, http.StatusForbidden, http.StatusServiceUnavailable, "billing_account_admission_unavailable", true},
		{"joined unavailable outranks cap", errors.Join(model.ErrBillingAccountAdmissionLimit, model.ErrBillingAccountAdmissionUnavailable), http.StatusForbidden, http.StatusServiceUnavailable, "billing_account_admission_unavailable", true},
		{"verified wallet shortage", moneyport.ErrWalletInsufficientBalance, 0, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota, false},
		{"database deadline is not a balance shortage", context.DeadlineExceeded, 0, http.StatusInternalServerError, types.ErrorCodeUpdateDataError, false},
		{"request cancellation is not a balance shortage", context.Canceled, 0, http.StatusInternalServerError, types.ErrorCodeUpdateDataError, false},
		{"SQL failure is not a balance shortage", &pgconn.PgError{Code: "57014", Message: privateDetail}, 0, http.StatusInternalServerError, types.ErrorCodeUpdateDataError, false},
		{"unproven balance-shaped text is not a shortage", errors.New("insufficient balance"), 0, http.StatusInternalServerError, types.ErrorCodeUpdateDataError, false},
		{"matching text is not a verified cap", errors.New(model.ErrBillingAccountAdmissionLimit.Error()), 0, http.StatusInternalServerError, types.ErrorCodeUpdateDataError, false},
		{"legacy declared API error remains the original", errors.New("synthetic funding refusal"), http.StatusConflict, http.StatusConflict, types.ErrorCodeRequestRejected, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outputReservationTestMode(t, "enforce")
			c, info := outputReservationFixture(t, "c")
			require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
			info.FinalPreConsumedQuota = originalHold
			originalQuote := info.PriceData.QuotaToPreConsume
			originalLimit := info.TieredBillingSnapshot.EstimatedCompletionTokens

			var refusal error = fmt.Errorf("%s: %w", privateDetail, tc.cause)
			if tc.typed && tc.declaredStatus == 0 {
				refusal = tc.cause
			}
			var declared *types.NewAPIError
			if tc.declaredStatus != 0 {
				code := types.ErrorCodeRequestRejected
				if tc.typed {
					code = types.ErrorCodeInsufficientUserQuota
				}
				declared = types.NewErrorWithStatusCode(refusal, code, tc.declaredStatus, types.ErrOptionWithSkipRetry())
				// A wrapped declared error is what the ordinary errors.As branch
				// sees; typed locally proven refusal wins even here.
				refusal = fmt.Errorf("wrapped response: %w", declared)
			}
			hold := &rejectedWireAdmissionHold{err: refusal}
			info.Billing = hold
			req := scopedReservationWireRequest(t, scopedReservationPlainWire)
			req.Header.Set("X-Fixture", "unchanged")

			apiErr := ValidateTextOutputReservationHTTP(c, req, info)
			require.NotNil(t, apiErr)
			require.Equal(t, tc.status, apiErr.StatusCode)
			require.Equal(t, tc.code, apiErr.GetErrorCode())
			require.True(t, types.IsSkipRetryError(apiErr))
			require.ErrorIs(t, apiErr, tc.cause)
			require.Same(t, hold, info.Billing)
			require.Equal(t, []int{200}, hold.targets)
			require.Equal(t, originalHold, hold.targets[0], "an already-covered body still needs a fresh reservation decision")
			require.Equal(t, originalHold, info.FinalPreConsumedQuota)
			require.Equal(t, originalQuote, info.PriceData.QuotaToPreConsume)
			require.Equal(t, originalLimit, info.TieredBillingSnapshot.EstimatedCompletionTokens)
			require.Equal(t, "unchanged", req.Header.Get("X-Fixture"))
			stillUnsent, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, scopedReservationPlainWire, string(stillUnsent))
			if tc.typed || declared == nil {
				require.NotContains(t, apiErr.Error(), privateDetail)
				require.NotContains(t, apiErr.ToOpenAIError().Message, privateDetail)
				require.NotContains(t, apiErr.ToClaudeError().Message, privateDetail)
				require.False(t, subscriptionPreConsumeAllowsWalletFallback(apiErr))
			} else if declared != nil {
				require.Same(t, declared, apiErr)
			}
		})
	}
}
