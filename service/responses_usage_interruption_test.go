package service

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesPreludeInterruptedIsNotUsageEvidence(t *testing.T) {
	for _, end := range []relaycommon.StreamEndReason{relaycommon.StreamEndReasonClientGone, relaycommon.StreamEndReasonTimeout, relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonEOF, relaycommon.StreamEndReasonDone} {
		t.Run(string(end), func(t *testing.T) {
			info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
			info.SetEstimatePromptTokens(100)
			a := NewResponsesUsageAccumulator(info)
			a.Observe(&dto.ResponsesStreamResponse{Type: "response.created"}, nil)
			a.Observe(&dto.ResponsesStreamResponse{Type: "response.in_progress"}, nil)
			info.StreamStatus.SetEndReason(end, context.Canceled)
			require.Nil(t, a.Finish(), "a prelude cannot authorize estimated prompt or per-request billing")
			require.Nil(t, a.Finish(), "repeated Finish must not revive an estimate")
		})
	}
	t.Run("completed_retains_normal_policy", func(t *testing.T) {
		info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
		info.SetEstimatePromptTokens(100)
		a := NewResponsesUsageAccumulator(info)
		a.Observe(&dto.ResponsesStreamResponse{Type: "response.completed"}, nil)
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
		usage := a.Finish()
		require.NotNil(t, usage)
		require.Equal(t, 100, usage.PromptTokens)
	})
}

func TestResponsesFailureWireEvidenceRequiresExplicitOptIn(t *testing.T) {
	for _, optIn := range []bool{false, true} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst})
		require.NoError(t, err)
		c.Request = c.Request.WithContext(ctx)
		info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
		info.RequestBillingMode(c)
		a := NewResponsesUsageAccumulator(info)
		if optIn {
			a.TrackReportedFailureUsage()
		}
		wire := &dto.Usage{InputTokens: 7, BillingUsage: &dto.BillingUsage{Source: dto.BillingUsageSourceOAIResponses, OpenAIUsage: &dto.Usage{InputTokens: 90}}}
		a.Observe(&dto.ResponsesStreamResponse{Type: "response.in_progress", Response: &dto.OpenAIResponsesResponse{Usage: wire}}, nil)
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, context.Canceled)
		if optIn {
			usage := a.FinishSpeedFailure()
			require.NotNil(t, usage)
			require.Nil(t, usage.BillingUsage)
			require.Equal(t, 7, usage.PromptTokens)
			require.True(t, info.SpeedBillingOpenAIWireEvidence)
		} else {
			usage := a.Finish()
			require.NotNil(t, usage)
			require.Nil(t, a.reported, "unmodified accumulator consumers need no second capture")
			require.NotNil(t, usage.BillingUsage, "default accumulator projection is unchanged")
			require.Equal(t, 7, usage.PromptTokens)
			require.False(t, info.SpeedBillingOpenAIWireEvidence)
		}
	}
}
