package relay

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func preserveAudioReceipt(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) {
	if dto.HasOpenAIUsageTokens(usage) {
		logger.LogWarn(c, fmt.Sprintf("event=audio_billing_receipt_review request_id=%q input_tokens=%d output_tokens=%d total_tokens=%d", c.GetString(common.RequestIdKey), usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens))
	}
	preserveUnknownRequestBilling(c, info)
}

func AudioHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	audioReq, ok := info.Request.(*dto.AudioRequest)
	if !ok {
		return types.NewError(errors.New("invalid request type"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(audioReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to AudioRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	ioReader, err := adaptor.ConvertAudioRequest(c, info, *request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	resp, err := adaptor.DoRequest(c, info, ioReader)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	statusCodeMappingStr := c.GetString("status_code_mapping")

	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	common.SetContextKey(c, constant.ContextKeyResponsesPartialUsage, false)
	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	audioUsage, _ := usage.(*dto.Usage)
	if newAPIError != nil {
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		if newAPIError.GetErrorCode() == service.ClientGoneErrorCode {
			common.SetContextKey(c, constant.ContextKeyStreamErrorHandled, true)
		}
		// Failed audio handlers may return actual provider measurements,
		// never the success-only duration estimate or the admission reserve.
		if !common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage) || audioUsage == nil || !service.ValidUsage(audioUsage) || audioUsage.PromptTokens < 0 || audioUsage.CompletionTokens < 0 {
			if common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage) && dto.HasOpenAIUsageTokens(audioUsage) || common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete) {
				preserveAudioReceipt(c, info, audioUsage)
			}
			return newAPIError
		}
		c.Set(requestBillingUsageObservedKey, true)
		info.SpeedBillingInterrupted = service.IsSpeedBillingSession(info)
		newAPIError = types.NewError(newAPIError, newAPIError.GetErrorCode(), types.ErrOptionWithSkipRetry())
	} else if audioUsage == nil || service.ResponsesUsageUnpriced(audioUsage) || common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete) {
		preserveAudioReceipt(c, info, audioUsage)
		return nil
	} else if openai.ConfirmedZeroTranscriptionUsage(c) && !info.PriceData.UsePrice && info.TieredBillingSnapshot == nil {
		// A documented zero receipt is not a missing receipt. For measured
		// token pricing, finish both admission owners without an estimate.
		c.Set(requestBillingUsageObservedKey, true)
		if err := service.SettleBilling(c, info, 0); err != nil {
			logger.LogError(c, common.LogText("failed to settle zero transcription usage: %v", err))
			preserveUnknownRequestBilling(c, info)
		}
		return nil
	}
	if audioUsage.CompletionTokenDetails.AudioTokens > 0 || audioUsage.PromptTokensDetails.AudioTokens > 0 {
		service.PostAudioConsumeQuota(c, info, audioUsage, nil)
	} else {
		service.PostTextConsumeQuota(c, info, audioUsage, nil)
	}
	return newAPIError
}
