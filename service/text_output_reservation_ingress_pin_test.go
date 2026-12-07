package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setIngressPinTestMode(t *testing.T, mode string) {
	t.Helper()
	found, err := config.GlobalConfig.Update("quota_setting", map[string]string{"output_reserve_mode": mode})
	require.NoError(t, err)
	require.True(t, found)
}

func preserveIngressPinTestPolicy(t *testing.T) {
	t.Helper()
	oldTargets := textOutputReservationTargetConfig.Load()
	oldSettings := config.Snapshot(config.GlobalConfig, operation_setting.GetQuotaSetting(), func(q *operation_setting.QuotaSetting) operation_setting.QuotaSetting {
		return operation_setting.QuotaSetting{OutputReserveMode: q.OutputReserveMode}
	})
	t.Cleanup(func() {
		textOutputReservationTargetConfig.Store(oldTargets)
		setIngressPinTestMode(t, oldSettings.OutputReserveMode)
	})
}

func serveIngressPinFixture(t *testing.T, method, route string, ownerID, tokenID int, handle gin.HandlerFunc) {
	t.Helper()
	router := gin.New()
	router.Handle(method, route, func(c *gin.Context) {
		// Only this fixture simulates what SetupContextForToken has already set.
		common.SetContextKey(c, constant.ContextKeyUserId, ownerID)
		c.Set("token_id", tokenID)
		handle(c)
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(method, route+"?user_id=7", strings.NewReader(`{"user":"7"}`))
	request.Header.Set("X-User-Id", "7")
	request.Header.Set("Authorization", "Bearer fixture-not-trusted-by-pin")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusNoContent, response.Code)
}

func TestTextOutputReservationIngressPinFreezesPositiveAndNegative(t *testing.T) {
	for _, tc := range []struct {
		name, initialTargets, initialMode, nextTargets, nextMode, wantMode string
		wantScoped                                                         bool
	}{
		{"selected under off survives global override", "7:chat", "off", "", "observe", "enforce", true},
		{"empty config stays unselected", "", "", "7:chat", "off", "", false},
		{"different target stays unselected", "8:chat", "off", "7:chat", "off", "off", false},
		{"global observe retains precedence", "7:chat", "observe", "7:chat", "off", "observe", false},
		{"global enforce stays distinct", "7:chat", "enforce", "7:chat", "off", "enforce", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preserveIngressPinTestPolicy(t)
			require.NoError(t, ConfigureTextOutputReservationTargets(tc.initialTargets))
			setIngressPinTestMode(t, tc.initialMode)
			serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
				_, _, err := PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
				require.ErrorIs(t, err, errTextOutputReservationIngressMissing)
				mode, scoped, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
				require.NoError(t, err)
				require.Equal(t, tc.wantMode, mode)
				require.Equal(t, tc.wantScoped, scoped)
				require.NoError(t, ConfigureTextOutputReservationTargets(tc.nextTargets))
				setIngressPinTestMode(t, tc.nextMode)
				mode, scoped, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
				require.NoError(t, err)
				require.Equal(t, tc.wantMode, mode)
				require.Equal(t, tc.wantScoped, scoped)
				// Mirror requestplugin.Reply's derived cancellation context and
				// later restoration. Neither is a new logical request, including
				// when a legacy/nonselected decision permits reply plugins.
				parent := c.Request.Context()
				wrapped, cancel := context.WithCancel(parent)
				defer cancel()
				c.Request = c.Request.WithContext(wrapped)
				mode, scoped, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
				require.NoError(t, err)
				require.Equal(t, tc.wantMode, mode)
				require.Equal(t, tc.wantScoped, scoped)
				c.Request = c.Request.WithContext(parent)
				mode, scoped, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
				require.NoError(t, err)
				require.Equal(t, tc.wantMode, mode)
				require.Equal(t, tc.wantScoped, scoped)
			})
		})
	}
}

func TestTextOutputReservationIngressPinRejectsUnsupportedBindings(t *testing.T) {
	preserveIngressPinTestPolicy(t)
	require.NoError(t, ConfigureTextOutputReservationTargets("7:chat,7:responses,7:claude"))
	setIngressPinTestMode(t, "off")
	for _, tc := range []struct {
		name, method, route string
		format              types.RelayFormat
		ownerID, tokenID    int
		valid               bool
	}{
		{"native chat", http.MethodPost, "/v1/chat/completions", types.RelayFormatOpenAI, 7, 11, true},
		{"native responses", http.MethodPost, "/v1/responses", types.RelayFormatOpenAIResponses, 7, 11, true},
		{"native claude", http.MethodPost, "/v1/messages", types.RelayFormatClaude, 7, 11, true},
		{"wrong method", http.MethodGet, "/v1/responses", types.RelayFormatOpenAIResponses, 7, 11, false},
		{"wrong format", http.MethodPost, "/v1/messages", types.RelayFormatOpenAI, 7, 11, false},
		{"prefix alias", http.MethodPost, "/v1/responses/compact", types.RelayFormatOpenAIResponses, 7, 11, false},
		{"playground", http.MethodPost, "/pg/chat/completions", types.RelayFormatOpenAI, 7, 11, false},
		{"no owner despite claimed metadata", http.MethodPost, "/v1/chat/completions", types.RelayFormatOpenAI, 0, 11, false},
		{"no authenticated key", http.MethodPost, "/v1/chat/completions", types.RelayFormatOpenAI, 7, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serveIngressPinFixture(t, tc.method, tc.route, tc.ownerID, tc.tokenID, func(c *gin.Context) {
				mode, scoped, err := PinTextOutputReservationIngress(c, tc.format)
				if !tc.valid {
					require.ErrorIs(t, err, errTextOutputReservationIngressIdentity)
					_, exists := c.Get(textOutputReservationIngressKey)
					require.False(t, exists)
					return
				}
				require.NoError(t, err)
				require.Equal(t, "enforce", mode)
				require.True(t, scoped)
			})
		})
	}
}

func TestTextOutputReservationIngressPinRejectsRebindingOrInvalidMode(t *testing.T) {
	preserveIngressPinTestPolicy(t)
	require.NoError(t, ConfigureTextOutputReservationTargets("7:chat,8:chat"))
	setIngressPinTestMode(t, "off")
	serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
		_, _, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.NoError(t, err)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 8, 11)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 12)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		common.SetContextKey(c, constant.ContextKeyUserId, 8)
		_, _, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		common.SetContextKey(c, constant.ContextKeyUserId, 7)
		c.Set("token_id", 12)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 12)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		c.Set("token_id", 11)
		original := c.Request
		c.Request = original.Clone(context.Background())
		_, _, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		unrelatedLineage := new(textOutputReservationIngressLineage)
		c.Request = original.WithContext(context.WithValue(original.Context(), textOutputReservationIngressContextKey{}, unrelatedLineage))
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		c.Request = original
		c.Set(textOutputReservationIngressKey, "corrupt")
		_, _, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
		require.ErrorIs(t, err, errTextOutputReservationIngressConflict)
	})
	setIngressPinTestMode(t, "not-a-mode")
	serveIngressPinFixture(t, http.MethodPost, "/v1/chat/completions", 7, 11, func(c *gin.Context) {
		_, _, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.ErrorIs(t, err, errTextOutputReservationIngressMode)
		setIngressPinTestMode(t, "off")
		_, _, err = PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		require.ErrorIs(t, err, errTextOutputReservationIngressMode)
		_, _, err = PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, 7, 11)
		require.ErrorIs(t, err, errTextOutputReservationIngressMode)
	})
}
