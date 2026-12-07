package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func TestSubscriptionPreConsumeFallbackRequiresTypedFundingDenial(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	for _, input := range []struct {
		name    string
		err     error
		message string
	}{
		{"no active", model.ErrSubscriptionPreConsumeNoActive, "no active subscription"},
		{"insufficient", fmt.Errorf("%w, need=%d", model.ErrSubscriptionPreConsumeInsufficient, 24), "subscription quota insufficient, need=24"},
	} {
		t.Run(input.name, func(t *testing.T) {
			if got := input.err.Error(); got != input.message {
				t.Fatalf("funding denial text changed: %q", got)
			}
			apiErr := subscriptionPreConsumeClientError(c, input.err)
			if apiErr == nil || apiErr.StatusCode != http.StatusForbidden ||
				apiErr.GetErrorCode() != types.ErrorCodeInsufficientUserQuota ||
				!types.IsSkipRetryError(apiErr) || types.IsRecordErrorLog(apiErr) {
				t.Fatal("typed denial did not preserve the public 403 contract")
			}
			want := i18n.T(c, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": input.message})
			if apiErr.Error() != want || !subscriptionPreConsumeAllowsWalletFallback(apiErr) {
				t.Fatal("typed denial lost its localized message or fallback authority")
			}
		})
	}

	for _, input := range []error{
		nil,
		context.DeadlineExceeded,
		errors.New("pre-consume outcome unconfirmed"),
		errors.New("no active subscription"),
		errors.New("subscription quota insufficient, need=24"),
		model.ErrSubscriptionQuotaExceeded,
	} {
		if apiErr := subscriptionPreConsumeClientError(c, input); apiErr != nil {
			t.Fatalf("unrelated outcome became a subscription denial: %v", input)
		}
	}
	other := types.NewErrorWithStatusCode(errors.New("unrelated quota condition"),
		types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
	if subscriptionPreConsumeAllowsWalletFallback(nil) || subscriptionPreConsumeAllowsWalletFallback(other) {
		t.Fatal("generic API status granted funding fallback authority")
	}
}
