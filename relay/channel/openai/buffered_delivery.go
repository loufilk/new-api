package openai

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Native transport counters may be local without a BillingUsage sidecar.
func markResponsesEstimate(c *gin.Context, accumulator *service.ResponsesUsageAccumulator) {
	if accumulator.Estimated() {
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
	}
}

// Keep the provider receipt separate from the successful wire estimate. An
// accepted upstream response is not proof that our JSON reached the caller.
func writeBufferedOpenAI(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, body []byte, measured, usage *dto.Usage) (*dto.Usage, *types.NewAPIError) {
	err := service.WriteResponseBytes(c, resp, body)
	if err == nil {
		err = helper.FlushWriter(c)
	}
	if err == nil {
		return usage, nil
	}
	apiErr := service.NewRelayClientGoneError(err)
	if info.StreamStatus == nil {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
	info.StreamStatus.MarkCancelled()
	info.StreamStatus.SetAPIError(apiErr)
	info.StreamStatus.RecordError(apiErr.Error())
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, false)
	// A prior buffered source may already carry a completed status. Force
	// unknown delivery when neither a real count nor completed tool exists.
	measured = info.InterruptedStreamUsage(measured, false)
	if measured == nil {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
	}
	common.SetContextKey(c, constant.ContextKeyResponsesPartialUsage, measured != nil)
	return measured, types.NewError(apiErr, apiErr.GetErrorCode(), types.ErrOptionWithSkipRetry())
}
