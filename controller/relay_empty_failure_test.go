package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEmptyPolicyRetryBoundary(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name               string
		pending, cancelled bool
	}{
		{"cancel after explicit empty rejection", false, true},
		{"cancel after pending submission", true, true},
		{"new attempt starts clean", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", nil)
			old := relaycommon.NewStreamStatus()
			old.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
			old.MarkNoEvent("", c.Writer.Size())
			info := &relaycommon.RelayInfo{IsStream: true, ChannelMeta: &relaycommon.ChannelMeta{}, StreamStatus: old}
			info.ChannelSetting.NoChargeEmptyFailure = true
			common.SetContextKey(c, constant.ContextKeyUpstreamRequestAttempted, true)
			common.SetContextKey(c, constant.ContextKeyUpstreamSubmissionPending, tc.pending)
			if tc.pending {
				require.Nil(t, relay.WaiveEmptyStreamFailure(c, info))
			} else {
				require.NotNil(t, relay.WaiveEmptyStreamFailure(c, info))
			}
			if tc.cancelled {
				cancel()
			} else {
				c.Set(helper.EmptyStreamUnconfirmedKey, true)
			}
			stopped := beginRelayBillingAttempt(c, info)
			if !tc.cancelled {
				require.Nil(t, stopped)
				require.Nil(t, info.StreamStatus)
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestAttempted))
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
				require.False(t, c.GetBool(helper.EmptyStreamUnconfirmedKey))
				return
			}
			require.NotNil(t, stopped)
			require.Same(t, old, info.StreamStatus)
			require.Equal(t, tc.pending, common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending))
			require.Equal(t, !tc.pending, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
			final := relay.RefundFailedRequestBilling(c, info, stopped)
			require.NotNil(t, final)
			require.Equal(t, tc.pending, relay.RequestBillingDeliveryUnknown(c))
			if tc.pending {
				require.True(t, types.IsSkipRetryError(final))
			}
		})
	}
}
