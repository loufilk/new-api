package common

import (
	"context"
	"net/http/httptest"
	"testing"

	hostcommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayBillingModeAndOwnerStayWithOriginalRequest(t *testing.T) {
	for _, mode := range []string{hostcommon.BillingModeStrict, hostcommon.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			snapshot := hostcommon.RequestBillingModeSnapshot{Mode: mode, Generation: 17}
			ctx, err := hostcommon.PinRequestBillingMode(c.Request.Context(), snapshot)
			require.NoError(t, err)
			var ownerMarked bool
			ctx = hostcommon.WithRequestBillingUnknownMarker(ctx, func(context.Context, string) error {
				ownerMarked = true
				return nil
			})
			c.Request = c.Request.WithContext(ctx)
			info := GenRelayInfoOpenAI(c, &dto.GeneralOpenAIRequest{})
			replacement := hostcommon.RequestBillingModeSnapshot{Mode: hostcommon.BillingModeStrict, Generation: 18}
			if mode == hostcommon.BillingModeStrict {
				replacement.Mode = hostcommon.BillingModeSpeedFirst
			}
			later, err := hostcommon.PinRequestBillingMode(context.Background(), replacement)
			require.NoError(t, err)
			c.Request = c.Request.WithContext(later)
			info.RetryIndex++
			assert.Equal(t, snapshot, info.RequestBillingMode(c))
			assert.Equal(t, mode == hostcommon.BillingModeSpeedFirst, info.IsSpeedBilling(nil))
			require.NoError(t, hostcommon.MarkRequestBillingUnknown(info.BillingRequestContext(), "settlement_failed"))
			assert.True(t, ownerMarked)
			assert.Equal(t, replacement, GenRelayInfoOpenAI(c, &dto.GeneralOpenAIRequest{}).RequestBillingMode(c))
		})
	}
}
