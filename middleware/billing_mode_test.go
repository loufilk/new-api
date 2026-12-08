package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBillingModeIngressIgnoresClientSelectionAndPinsBeforeHandlers(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions?billing_mode=speed_first", strings.NewReader(`{"billing_mode":"speed_first","generation":99}`))
	c.Request.Header.Set("X-Billing-Mode", "speed_first")
	c.Set("id", 41)
	finish, admitted := enterRequestBillingMode(c)
	require.True(t, admitted)
	defer finish()
	pinned, ok := common.LoadRequestBillingMode(c.Request.Context())
	require.True(t, ok)
	require.Equal(t, common.BillingModeStrict, pinned.Mode)
	require.Zero(t, pinned.Generation)
	cfg.Enabled = true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.Equal(t, pinned, common.GinRequestBillingMode(c), "later startup/default changes must not move an admitted invocation")
}

func TestBillingModeIngressRejectsUnpreparedGateBeforeHandler(t *testing.T) {
	require.NoError(t, i18n.Init())
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled, cfg.HotSwitchEnabled = false, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("id", 41)
	finish, admitted := enterRequestBillingMode(c)
	require.False(t, admitted)
	require.Nil(t, finish)
	require.True(t, c.IsAborted())
	require.Equal(t, http.StatusServiceUnavailable, writer.Code)
	require.Equal(t, "1", writer.Header().Get("Retry-After"))
	require.Contains(t, writer.Body.String(), "billing_mode_unavailable")
}

func TestBillingModeNestedPanicMarksOuterOwnerBeforeRecovery(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("id", 41)
	marked := false
	ctx := common.WithRequestBillingUnknownMarker(t.Context(), func(ctx context.Context, reason string) error {
		require.NoError(t, ctx.Err())
		require.Equal(t, "request_panicked", reason)
		marked = true
		return nil
	})
	ctx = context.WithValue(ctx, billingModeLeaseContextKey{}, &requestBillingModeLease{userID: 41})
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
	require.PanicsWithValue(t, "upstream interrupted", func() {
		finish, admitted := enterRequestBillingMode(c)
		require.True(t, admitted)
		defer finish()
		panic("upstream interrupted")
	})
	require.True(t, marked, "an inner recovery must not hide the unknown outcome from the outer admission owner")
}
