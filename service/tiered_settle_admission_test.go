package service

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type rejectedGroupRepriceHold struct {
	relaycommon.BillingSettler // Any phase other than the expected reserve must fail.
	err                        error
	targets                    []int
	presubmit                  bool
}

func (hold *rejectedGroupRepriceHold) Reserve(quota int) error {
	hold.targets = append(hold.targets, quota)
	return hold.err
}

func (hold *rejectedGroupRepriceHold) ReserveBeforeSubmit(quota int) error {
	hold.presubmit = true
	return hold.Reserve(quota)
}

func TestGroupRepricePreservesTypedAccountAdmissionRefusals(t *testing.T) {
	const privateDetail = "synthetic-private-policy-driver-detail"

	for _, branch := range []struct {
		name                    string
		legacy                  bool
		ratioBefore, ratioAfter float64
		target                  int
		presubmit               bool
		legacyStatus            int
		legacyCode              types.ErrorCode
	}{
		{"legacy increase", true, 1, 2, 40, true, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota},
		{"tiered increase", false, 1, 2, 40, true, http.StatusForbidden, types.ErrorCodeInsufficientUserQuota},
		{"tiered already covered", false, 1, 1, 20, false, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
		{"tiered decrease", false, 2, 1, 20, false, http.StatusInternalServerError, types.ErrorCodeUpdateDataError},
	} {
		t.Run(branch.name, func(t *testing.T) {
			for _, outcome := range []struct {
				name   string
				cause  error
				status int
				code   types.ErrorCode
				typed  bool
			}{
				{"verified cap", model.ErrBillingAccountAdmissionLimit, http.StatusTooManyRequests, "billing_account_admission_limit", true},
				{"unavailable", model.ErrBillingAccountAdmissionUnavailable, http.StatusServiceUnavailable, "billing_account_admission_unavailable", true},
				{"unavailable takes precedence over cap", errors.Join(model.ErrBillingAccountAdmissionLimit, model.ErrBillingAccountAdmissionUnavailable), http.StatusServiceUnavailable, "billing_account_admission_unavailable", true},
				{"legacy matching text is not a typed refusal", errors.New(model.ErrBillingAccountAdmissionUnavailable.Error()), branch.legacyStatus, branch.legacyCode, false},
			} {
				t.Run(outcome.name, func(t *testing.T) {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
					cause := fmt.Errorf("%s: %w", privateDetail, outcome.cause)
					var refusal error = cause
					if outcome.typed {
						// An outer API envelope claiming insufficient funds cannot
						// replace the locally identified typed admission result.
						refusal = types.NewErrorWithStatusCode(cause, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
					}
					originalHold := int(20 * branch.ratioBefore)
					hold := &rejectedGroupRepriceHold{err: refusal}
					info := &relaycommon.RelayInfo{
						Billing:               hold,
						FinalPreConsumedQuota: originalHold,
						PriceData:             hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: branch.ratioAfter}},
					}
					if branch.legacy {
						base := 20.0
						info.LegacyQuotaBeforeGroup, info.LegacyReservedGroupRatio = &base, branch.ratioBefore
					} else {
						info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
							BillingMode: "tiered_expr", GroupRatio: branch.ratioBefore,
							EstimatedQuotaBeforeGroup: 20, EstimatedQuotaAfterGroup: originalHold,
						}
					}

					apiErr := PrepareTieredBillingForSelectedGroup(c, info)
					require.NotNil(t, apiErr)
					require.Equal(t, outcome.status, apiErr.StatusCode)
					require.Equal(t, outcome.code, apiErr.GetErrorCode())
					require.True(t, types.IsSkipRetryError(apiErr))
					require.ErrorIs(t, apiErr, outcome.cause)
					require.Same(t, hold, info.Billing)
					require.Equal(t, originalHold, info.FinalPreConsumedQuota)
					require.Equal(t, []int{branch.target}, hold.targets)
					require.Equal(t, branch.presubmit, hold.presubmit)
					if outcome.typed {
						require.NotContains(t, apiErr.Error(), privateDetail)
						require.NotContains(t, apiErr.ToOpenAIError().Message, privateDetail)
						require.NotContains(t, apiErr.ToClaudeError().Message, privateDetail)
						require.False(t, subscriptionPreConsumeAllowsWalletFallback(apiErr))
					}
				})
			}
		})
	}
}
