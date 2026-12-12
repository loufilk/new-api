package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newAgentSimpleCommandContext(body string, signedIn bool) (*gin.Context, *httptest.ResponseRecorder, *strings.Reader) {
	reader := strings.NewReader(body)
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/synthetic", reader)
	if signedIn {
		ctx.Set("id", 17)
		ctx.Set("session_id", "agent-command-synthetic")
		ctx.Set("auth_version", int64(1))
		ctx.Set("session_version", int64(2))
	}
	return ctx, response, reader
}

// This matrix also runs against the original handlers before extraction.
func TestAgentSimpleCommandHTTP(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	const invalid = `{"success":false,"message":"invalid simplified agent request","message_key":"invalid simplified agent request"}`
	const forbidden = `{"success":false,"message":"simplified agent permission denied","message_key":"simplified agent permission denied"}`
	for _, endpoint := range []struct {
		name    string
		handler gin.HandlerFunc
	}{
		{"CreateAgentSimpleCode", CreateAgentSimpleCode},
		{"UpdateAgentSimplePaymentFee", UpdateAgentSimplePaymentFee},
		{"UpdateAgentSimpleStatus", UpdateAgentSimpleStatus},
		{"TransferAgentSimplePaymentProfit", TransferAgentSimplePaymentProfit},
		{"WithdrawAgentSimplePayment", WithdrawAgentSimplePayment},
		{"AdjustAgentSimpleBalance", AdjustAgentSimpleBalance},
		{"SetAgentSimpleCreditLimit", SetAgentSimpleCreditLimit},
		{"RepayAgentSimpleCredit", RepayAgentSimpleCredit},
		{"RecordAgentSimpleWithdrawal", RecordAgentSimpleWithdrawal},
		{"SettleAgentSimpleExit", SettleAgentSimpleExit},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			t.Run("identity_before_decode", func(t *testing.T) {
				ctx, response, body := newAgentSimpleCommandContext("{", false)
				endpoint.handler(ctx)
				require.Equal(t, 1, body.Len())
				require.Equal(t, http.StatusForbidden, response.Code)
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
				require.JSONEq(t, forbidden, response.Body.String())
			})
			for _, tc := range []struct{ name, body string }{
				{"empty", ""},
				{"malformed", "{"},
				{"unknown", `{"unexpected_field":1}`},
				{"second_object", "{} {}"},
				{"trailing", "{} !"},
				{"overflow", "{}" + strings.Repeat(" ", (64<<10)-1)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx, response, _ := newAgentSimpleCommandContext(tc.body, true)
					endpoint.handler(ctx)
					require.Equal(t, http.StatusBadRequest, response.Code)
					require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
					require.JSONEq(t, invalid, response.Body.String())
				})
			}
		})
	}
}

func TestAgentSimpleCommandCompliance(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	operation_setting.GetPaymentSetting().ComplianceConfirmed = false
	ctx, response, body := newAgentSimpleCommandContext("{", false)
	TransferAgentSimplePaymentProfit(ctx)
	require.Equal(t, 1, body.Len())
	require.Equal(t, http.StatusForbidden, response.Code)
	require.JSONEq(t, `{"success":false,"message":"Payment compliance terms are not confirmed","message_key":"Payment compliance terms are not confirmed"}`, response.Body.String())
}
