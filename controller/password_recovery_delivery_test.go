package controller

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordRecoveryDeliveryUsesStoredMailboxAndRevokesOnlyFailedFlow(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "delivered"
		if failed {
			name = "failed_delivery_with_newer_link"
		}
		t.Run(name, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			const stored = "MixedCase+alias@Example.invalid"
			email := model.NormalizeEmail(stored)
			require.NoError(t, model.DB.Model(user).Updates(map[string]any{
				"email": stored, "email_verified_address": email,
				"email_verified_at": time.Now().Unix(), "email_verification_version": 1,
			}).Error)
			configureEmailDelivery(t, map[string]string{
				"EmailProvider": "resend", "ResendApiKey": "fixture-key", "ResendFrom": "sender@example.invalid",
			})
			originalAddress := system_setting.ServerAddress
			system_setting.ServerAddress = "https://console.example.invalid"
			t.Cleanup(func() { system_setting.ServerAddress = originalAddress })
			var deliveredToken, newerToken string
			calls := 0
			http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
				calls++
				var body struct {
					To   []string `json:"to"`
					HTML string   `json:"html"`
				}
				require.NoError(t, common.DecodeJson(request.Body, &body))
				assert.Equal(t, []string{stored}, body.To)
				_, remainder, ok := strings.Cut(body.HTML, `href="https://console.example.invalid/user/reset?`)
				require.True(t, ok)
				query, _, ok := strings.Cut(remainder, `"`)
				require.True(t, ok)
				values, err := url.ParseQuery(html.UnescapeString(query))
				require.NoError(t, err)
				assert.Equal(t, email, values.Get("email"))
				deliveredToken = values.Get("token")
				require.Len(t, deliveredToken, 43)
				if failed {
					newer, err := model.IssuePasswordRecovery(t.Context(), email, time.Minute)
					require.NoError(t, err)
					newerToken = newer.Token
					return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"fixture-delivery"}`))}, nil
			})
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape(strings.ToUpper(email)), nil)
			SendPasswordResetEmail(c)
			assert.Equal(t, http.StatusOK, response.Code)
			assert.JSONEq(t, `{"success":true,"message":""}`, response.Body.String())
			require.Equal(t, 1, calls)
			match := model.AuthFlowMatch{Purpose: model.AuthFlowPurposePasswordRecovery}
			_, err := model.GetAuthFlow(deliveredToken, match)
			if failed {
				assert.ErrorIs(t, err, model.ErrAuthFlowConsumed)
				_, err = model.GetAuthFlow(newerToken, match)
				require.NoError(t, err, "failed delivery must not revoke the newer link")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestPasswordRecoveryRejectsLookAlikeAndExpiredProof(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	const email = "owner@example.invalid"
	require.NoError(t, model.DB.Model(user).Updates(map[string]any{
		"email": email, "email_verified_address": email,
		"email_verified_at": time.Now().Unix(), "email_verification_version": 1,
	}).Error)
	_, err := model.IssuePasswordRecovery(t.Context(), "ówner@example.invalid", time.Minute)
	require.ErrorIs(t, err, model.ErrAuthFlowInvalid)
	delivery, err := model.IssuePasswordRecovery(t.Context(), "OWNER@example.invalid", time.Minute)
	require.NoError(t, err)
	assert.Equal(t, email, delivery.Email)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ? AND user_id = ?", model.AuthFlowPurposePasswordRecovery, user.Id).
		Update("expires_at", time.Now().Add(-time.Second)).Error)
	_, err = model.FinishPasswordRecovery(email, delivery.Token, "Fixture-password-12")
	require.ErrorIs(t, err, model.ErrAuthFlowExpired)
}
