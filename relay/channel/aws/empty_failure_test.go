package aws

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEmptyPolicyBedrockSDKClosure(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name                                            string
		sourceErr                                       error
		disabled, chunk, cancel, pending, marked, waive bool
	}{
		{name: "clean SDK close, prior attempt had events", marked: true, waive: true},
		{name: "disabled", disabled: true, marked: true},
		{name: "one chunk is not empty", chunk: true},
		{name: "read error", sourceErr: io.ErrUnexpectedEOF},
		{name: "SDK timeout", sourceErr: context.DeadlineExceeded},
		{name: "client left", cancel: true},
		{name: "pending accepted work", pending: true, marked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{IsStream: true, ChannelMeta: &relaycommon.ChannelMeta{}, StreamStatus: relaycommon.NewStreamStatus(), ReceivedResponseCount: 2}
			info.StreamStatus.RequireTerminal()
			info.ChannelSetting.NoChargeEmptyFailure = !tc.disabled
			common.SetContextKey(c, constant.ContextKeyUpstreamSubmissionPending, tc.pending)
			before := info.ReceivedResponseCount
			if tc.chunk {
				info.ReceivedResponseCount++
			}
			if tc.cancel {
				cancel()
			}
			apiErr := bedrockEmptyStreamFailure(c, info, before, tc.sourceErr)
			require.Equal(t, tc.marked, info.StreamStatus.EndedWithoutEvent())
			require.Equal(t, tc.waive, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
			require.Equal(t, tc.waive, apiErr != nil)
			if tc.waive {
				require.Equal(t, types.ErrorCodeEmptyResponse, apiErr.GetErrorCode())
			}
			require.False(t, c.Writer.Written())
		})
	}
}
