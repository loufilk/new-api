package controller

import (
	"context"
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
	"github.com/QuantumNous/new-api/pkg/lifecycle"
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
			installAccountMailWorkers(t)
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape(strings.ToUpper(email)), nil)
			SendPasswordResetEmail(c)
			waitForAccountMail(t)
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

func waitForAccountMail(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.NoError(t, accountEmailSlots.Acquire(ctx, accountEmailCapacity))
	accountEmailSlots.Release(accountEmailCapacity)
}

func TestAccountMailAdmissionAndPolicies(t *testing.T) {
	reg, signup, verify, login := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, common.PasswordLoginEnabled
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, common.PasswordLoginEnabled = reg, signup, verify, login
	})
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, common.PasswordLoginEnabled = false, true, true, false
	for _, fn := range []gin.HandlerFunc{SendEmailVerification, SendPasswordResetEmail, ResetPassword} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/?email=someone@example.com", nil)
		fn(c)
		require.Contains(t, w.Body.String(), `"success":false`)
	}
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = false
	require.False(t, registrationEmailAllowed())
	common.PasswordRegisterEnabled = true
	common.EmailVerificationEnabled = false
	require.False(t, registrationEmailAllowed())
	installAccountMailWorkers(t)
	require.True(t, accountEmailSlots.TryAcquire(accountEmailCapacity))
	defer accountEmailSlots.Release(accountEmailCapacity)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	dispatchAccountEmail(c, "blocked@example.invalid", func(context.Context, string) { t.Error("queue overflow") })
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestAccountMailRespondsBeforeDelivery(t *testing.T) {
	installAccountMailWorkers(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	done := make(chan struct{})
	dispatchAccountEmail(c, "test@example.invalid", func(ctx context.Context, email string) {
		select {
		case <-done:
		case <-ctx.Done():
			t.Error("response waited for delivery")
		}
	})
	close(done)
	waitForAccountMail(t)
	require.JSONEq(t, `{"success":true,"message":""}`, w.Body.String())
}

func installAccountMailWorkers(t *testing.T) *lifecycle.Group {
	t.Helper()
	group := lifecycle.NewGroup()
	previous := accountEmailWorkers.Swap(group)
	t.Cleanup(func() {
		group.BeginDrain()
		group.ForceCancel()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		assert.NoError(t, group.Wait(ctx))
		accountEmailWorkers.Store(previous)
	})
	return group
}

func TestAccountMailOwnerBoundWithAndWithoutDiagnostics(t *testing.T) {
	previousMail, previousDiagnostics := accountEmailWorkers.Load(), keyDiagnosticWorkers.Load()
	defer accountEmailWorkers.Store(previousMail)
	defer keyDiagnosticWorkers.Store(previousDiagnostics)
	for _, diagnostics := range []bool{false, true} {
		group := lifecycle.NewGroup()
		// Close admission first: only check binding, never run plugin sync.
		group.BeginDrain()
		group.ForceCancel()
		StartProcessRuntimeWorkers(group, 0, diagnostics)
		require.Same(t, group, accountEmailWorkers.Load())
	}
}

func TestAccountMailAdmissionFollowsProcessDrain(t *testing.T) {
	group := installAccountMailWorkers(t)
	reject := func(email string) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		dispatchAccountEmail(c, email, func(context.Context, string) { t.Error("unexpected delivery") })
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.JSONEq(t, `{"success":false,"message":"Please try again later."}`, w.Body.String())
	}
	accountEmailWorkers.Store(nil)
	reject("first@example.invalid")
	accountEmailWorkers.Store(group)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	request, cancel := context.WithCancel(t.Context())
	c.Request = httptest.NewRequestWithContext(request, http.MethodGet, "/", nil)
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	dispatchAccountEmail(c, "second@example.invalid", func(ctx context.Context, _ string) {
		started <- ctx
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	cancel()
	group.BeginDrain()
	require.Equal(t, http.StatusOK, w.Code)
	select {
	case work := <-started:
		require.NoError(t, work.Err())
		deadline, ok := work.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 45*time.Second)
	case <-time.After(3 * time.Second):
		t.Fatal("accepted work never started")
	}
	reject("second@example.invalid")
	reject("third@example.invalid")
	require.ErrorIs(t, group.Wait(request), context.Canceled, "drain must still be waiting")
	close(release)
	join, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	require.NoError(t, group.Wait(join))
	require.True(t, accountEmailSlots.TryAcquire(accountEmailCapacity), "refusal leaked a slot")
	accountEmailSlots.Release(accountEmailCapacity)
}

func TestAccountMailForcedCancellationJoinsBoundedCleanup(t *testing.T) {
	group := installAccountMailWorkers(t)
	started := make(chan struct{})
	cleaning := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	require.True(t, submitAccountEmail("test@example.invalid", func(ctx context.Context, _ string) {
		close(started)
		<-ctx.Done()
		cleanupAccountEmail(ctx, func(cleanup context.Context) error {
			cleaning <- cleanup
			select {
			case <-release:
				return nil
			case <-cleanup.Done():
				return cleanup.Err()
			}
		})
	}))
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("delivery did not start")
	}
	group.BeginDrain()
	group.ForceCancel()
	select {
	case cleanup := <-cleaning:
		require.NoError(t, cleanup.Err())
		deadline, ok := cleanup.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
	case <-time.After(3 * time.Second):
		t.Fatal("force cancel did not reach the delivery")
	}
	probe, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, group.Wait(probe), context.Canceled, "cleanup must still be owned")
}
