package service

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// Retain errors.Is/As identity internally without exposing driver details,
// credential facts or request-specific error text in any protocol's response.
type billingReservationClientError struct {
	cause   error
	message string
}

func (e *billingReservationClientError) Error() string { return e.message }
func (e *billingReservationClientError) Unwrap() error { return e.cause }

func newBillingReservationClientError(c *gin.Context, cause error, code types.ErrorCode, status int, message string) *types.NewAPIError {
	opts := []types.NewAPIErrorOptions{types.ErrOptionWithSkipRetry()}
	if status < 500 {
		opts = append(opts, types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewErrorWithStatusCode(&billingReservationClientError{cause: cause, message: i18n.T(c, message)}, code, status, opts...)
}

// Only locally proven Key rejection becomes an authorization error. SQL and
// transport failures, missing rows, and identity inconsistencies are not proof
// of revocation. This mapper is pre-dispatch only, never terminal settlement.
func billingTokenReservationError(c *gin.Context, err error) *types.NewAPIError {
	switch {
	case errors.Is(err, model.ErrTokenInvalid):
		return newBillingReservationClientError(c, err, types.ErrorCodeAccessDenied, http.StatusForbidden, i18n.MsgTokenInvalid)
	case errors.Is(err, model.ErrTokenDailyQuota):
		return newBillingReservationClientError(c, err, "daily_quota_exceeded", http.StatusForbidden, i18n.MsgQuotaInsufficient)
	case errors.Is(err, model.ErrBillingTokenInsufficient):
		return newBillingReservationClientError(c, err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, i18n.MsgQuotaInsufficient)
	default:
		return nil
	}
}

// Admission refusal is neither a Key balance error nor subscription overflow.
// Check unavailable first: mixed/ambiguous errors never become a verified cap.
func billingAccountAdmissionReservationError(c *gin.Context, err error) *types.NewAPIError {
	switch {
	case errors.Is(err, model.ErrBillingAccountAdmissionUnavailable):
		return newBillingReservationClientError(c, err, "billing_account_admission_unavailable", http.StatusServiceUnavailable, i18n.MsgRetryLater)
	case errors.Is(err, model.ErrBillingAccountAdmissionLimit):
		return newBillingReservationClientError(c, err, "billing_account_admission_limit", http.StatusTooManyRequests, i18n.MsgRelayRequestRejected)
	default:
		return nil
	}
}

func billingReservationRetryError(c *gin.Context, err error) *types.NewAPIError {
	if admissionErr := billingAccountAdmissionReservationError(c, err); admissionErr != nil {
		return admissionErr
	}
	var apiErr *types.NewAPIError
	if errors.As(err, &apiErr) {
		return apiErr // alternate funding keeps its declared protocol/error contract
	}
	if tokenErr := billingTokenReservationError(c, err); tokenErr != nil {
		return tokenErr
	}
	switch {
	case errors.Is(err, moneyport.ErrWalletInsufficientBalance), errors.Is(err, ErrModelBonusNotSupported), errors.Is(err, model.ErrSubscriptionQuotaExceeded):
		return newBillingReservationClientError(c, err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, i18n.MsgQuotaInsufficient)
	case errors.Is(err, model.ErrBillingFinalized):
		return newBillingReservationClientError(c, err, types.ErrorCodeRequestRejected, http.StatusForbidden, i18n.MsgOperationFailed)
	}
	// Retired subscription allowance is a source-proven business refusal, not a
	// database failure. Do not reinterpret arbitrary driver text as this state.
	if code, _ := model.BillingRefundErrorCode(err); code == "subscription_period_changed" {
		return newBillingReservationClientError(c, err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, i18n.MsgQuotaInsufficient)
	}
	return newBillingReservationClientError(c, err, types.ErrorCodeUpdateDataError, http.StatusInternalServerError, i18n.MsgUpdateFailed)
}
