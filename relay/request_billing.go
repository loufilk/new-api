package relay

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

const requestBillingUsageObservedKey = "request_billing_usage_observed"
const requestBillingDeliveryUnknownKey = "request_billing_delivery_unknown"
const requestBillingNotSubmittedKey = "request_billing_not_submitted"

// RequestBillingDeliveryUnknown reports the shared relay's uncertain upstream
// delivery decision so an owner-only diagnostic never misstates it as rejected.
func RequestBillingDeliveryUnknown(c *gin.Context) bool {
	return c.GetBool(requestBillingDeliveryUnknownKey)
}

// CheckScopedChatBillingHandoff is an intentionally uncalled, scoped-only
// pre-estimator seam. It never authorizes estimation, a hold or a send: even a
// structurally supported DTO returns a fixed refusal until the original bounded
// body/parse receipt and concrete native sender/attempt proof are wired. A caller
// MUST NOT interpret its errors as permission to fall back to ordinary billing.
// In particular, this must not be inserted into PrepareRequestBilling to infer
// scope from a missing marker. Ordinary/global paths remain completely separate.
func CheckScopedChatBillingHandoff(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	refuse := func() *types.NewAPIError {
		return types.NewError(errors.New("scoped chat billing handoff is not qualified"), "scoped_chat_billing_handoff_unavailable",
			types.ErrOptionWithStatusCode(http.StatusServiceUnavailable), types.ErrOptionWithSkipRetry())
	}
	if info == nil || info.RelayFormat != types.RelayFormatOpenAI || info.RelayMode != relayconstant.RelayModeChatCompletions {
		return refuse()
	}
	mode, scoped, err := service.PinnedTextOutputReservationIngress(c, info.RelayFormat, info.UserId, info.TokenId)
	if err != nil || !scoped || mode != "enforce" {
		return refuse() // No re-Pin, current config read or ordinary-path fallback.
	}
	request, ok := info.Request.(*dto.GeneralOpenAIRequest)
	if !ok || request == nil || request.Model != info.OriginModelName || !scopedChatBillingDTOIsPlainText(request) ||
		info.IsStream != (request.Stream != nil && *request.Stream) {
		return types.NewError(errors.New("scoped chat billing requires an unchanged bounded plain-text request"), "scoped_chat_billing_request_unsupported",
			types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
	}
	// No request methods (GetTokenCountMeta/MarshalJSON/etc.), body reads,
	// estimator/media work, moderation bypass, pricing or wallet writes above.
	// A matching model/cap and pin are not original-body or native-wire evidence.
	return refuse()
}

func scopedChatBillingDTOIsPlainText(request *dto.GeneralOpenAIRequest) bool {
	if request == nil || len(request.Model) == 0 || len(request.Model) > 256 ||
		(request.MaxTokens == nil) == (request.MaxCompletionTokens == nil) {
		return false
	}
	cap := request.MaxTokens
	if cap == nil {
		cap = request.MaxCompletionTokens
	}
	if *cap == 0 || uint64(*cap) > uint64(common.MaxRequestTokens) {
		return false
	}
	// Reuse the pure raw classifier's model/alias rules with bounded primitive
	// data only. This probe is NOT the original body and never creates a receipt.
	modelProbe := `{"model":` + strconv.Quote(request.Model) + `,"messages":[{"role":"user","content":""}],"max_tokens":1}`
	if service.ValidateScopedTextIngressShape([]byte(modelProbe), types.RelayFormatOpenAI) != nil {
		return false
	}
	if request.StreamOptions != nil && (request.Stream == nil || !*request.Stream || !request.StreamOptions.IncludeUsage || request.StreamOptions.IncludeObfuscation) {
		return false
	}
	if request.Store != nil && (len(request.Store) != 5 || string(request.Store) != "false") {
		return false
	}
	// IsZero inspects fields without invoking methods. Clearing the allowlist
	// on a shallow local copy also rejects newly added, nonzero DTO controls and
	// nil-vs-empty raw tool fields; MarshalJSON could silently drop some of them.
	rest := *request
	rest.Model, rest.Messages, rest.Stream, rest.StreamOptions = "", nil, nil, nil
	rest.MaxTokens, rest.MaxCompletionTokens, rest.Store = nil, nil, nil
	if !reflect.ValueOf(rest).IsZero() || len(request.Messages) == 0 || len(request.Messages) > 8192 {
		return false
	}
	bytesLeft, nodesLeft := service.MaxScopedTextIngressBytes-len(request.Model), 8192
	consumeText := func(value string) bool {
		if len(value) > bytesLeft || !utf8.ValidString(value) {
			return false
		}
		bytesLeft -= len(value)
		return true
	}
	for _, message := range request.Messages {
		nodesLeft--
		if nodesLeft < 0 {
			return false
		}
		switch message.Role {
		case "system", "developer", "user", "assistant":
		default:
			return false
		}
		if !consumeText(message.Role) {
			return false
		}
		if message.Name != nil {
			if len(*message.Name) == 0 || len(*message.Name) > 64 || !consumeText(*message.Name) {
				return false
			}
			for _, ch := range *message.Name {
				if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
					return false
				}
			}
		}
		remainder := message
		remainder.Role, remainder.Content, remainder.Name = "", nil, nil
		if !reflect.ValueOf(remainder).IsZero() {
			return false // Includes tools, reasoning and pre-populated media cache.
		}
		switch content := message.Content.(type) {
		case string:
			if !consumeText(content) {
				return false
			}
		case []any:
			if len(content) == 0 || len(content) > nodesLeft {
				return false
			}
			nodesLeft -= len(content)
			for _, raw := range content {
				block, ok := raw.(map[string]any)
				if !ok || len(block) != 2 {
					return false
				}
				kind, kindOK := block["type"].(string)
				text, textOK := block["text"].(string)
				if !kindOK || kind != "text" || !textOK || !consumeText(text) {
					return false
				}
			}
		default:
			return false // No method calls, media objects, arbitrary maps or trees.
		}
	}
	return true
}

// PrepareRequestBilling estimates and reserves one request's charge. Transports
// provide the current request body through BodyStorage or BillingRequestInput;
// channel retries retain the resulting billing session and pricing snapshot.
func PrepareRequestBilling(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	info.RequestBillingMode(c)
	if apiErr := service.ValidateBillingAccountAdmissionRequest(c, info); apiErr != nil {
		return apiErr
	}
	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	meta := &types.TokenCountMeta{TokenType: types.TokenTypeTokenizer}
	if info.Request != nil && (needSensitiveCheck || constant.CountToken) {
		meta = info.Request.GetTokenCountMeta()
	} else {
		// Avoid building CombineText when only the pricing quantities are needed.
		switch request := info.Request.(type) {
		case *dto.GeneralOpenAIRequest:
			meta.MaxTokens = int(max(lo.FromPtr(request.MaxTokens), lo.FromPtr(request.MaxCompletionTokens)))
		case *dto.OpenAIResponsesRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxOutputTokens))
		case *dto.ClaudeRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxTokens))
		case *dto.ImageRequest:
			meta = request.GetTokenCountMeta()
		}
	}

	if meta != nil {
		if apiErr := service.CheckRequestSensitiveText(c, meta.CombineText); apiErr != nil {
			return apiErr
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, info)
	if err != nil {
		return types.NewError(err, types.ErrorCodeCountTokenFailed)
	}
	info.SetEstimatePromptTokens(tokens)

	quotaSetting := operation_setting.SnapshotQuotaSetting()
	if apiErr := prepareRequestBillingQuote(c, info, tokens, meta, quotaSetting); apiErr != nil {
		return apiErr
	}
	priceData := info.PriceData
	if apiErr := service.CheckModelTestAccess(c); apiErr != nil {
		return apiErr
	}
	if priceData.FreeModel {
		if info.RelayFormat == types.RelayFormatOpenAIRealtime {
			return service.PreConsumeFreeRealtimeBilling(c, info)
		}
		if info.IsSpeedBilling(c) {
			return service.PreConsumeBilling(c, 0, info)
		}
		logger.LogInfo(c, common.LogText("model %s is free, skipping pre-consume", info.OriginModelName))
		return nil
	}
	return service.PreConsumeBilling(c, priceData.QuotaToPreConsume, info)
}

// prepareRequestBillingQuote prepares the price and optional text reserve
// with one quota policy for both stages, without acquiring a billing hold.
func prepareRequestBillingQuote(c *gin.Context, info *relaycommon.RelayInfo, tokens int, meta *types.TokenCountMeta, quotaSetting operation_setting.QuotaSetting) *types.NewAPIError {
	_, err := helper.ModelPriceHelperWithQuotaSetting(c, info, tokens, meta, quotaSetting)
	if err != nil {
		if errors.Is(err, model.ErrUserGroupPricingUnavailable) {
			return types.NewError(errors.New(i18n.T(c, i18n.MsgUserGroupPricingUnavailable)), "user_group_pricing_unavailable", types.ErrOptionWithStatusCode(http.StatusServiceUnavailable), types.ErrOptionWithSkipRetry())
		}
		if errors.Is(err, model.ErrGroupConfigChanged) {
			return types.NewError(errors.New(i18n.T(c, i18n.MsgGroupConfigChanged)), "group_config_changed", types.ErrOptionWithStatusCode(http.StatusServiceUnavailable), types.ErrOptionWithSkipRetry())
		}
		return types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
	}
	return service.PrepareTextOutputReservationWithQuotaSetting(c, info, meta, quotaSetting)
}

// RefundFailedRequestBilling applies the common final-failure policy after all
// eligible attempts have ended. A settled BillingSession never refunds again.
func RefundFailedRequestBilling(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) *types.NewAPIError {
	if apiErr == nil {
		return nil
	}
	if info.ChannelMeta != nil {
		apiErr = service.NormalizeViolationFeeError(apiErr, info.ChannelType)
	}
	apiErr = PreserveFailedRequestBilling(c, info, apiErr)
	if c.GetBool(requestBillingDeliveryUnknownKey) {
		return apiErr
	}
	if info.Billing != nil {
		info.Billing.Refund(c)
	}
	if apiErr.GetErrorCode() == types.ErrorCodeEmptyResponse && info.ChannelMeta != nil && info.ChannelSetting.NoChargeEmptyFailure && info.StreamStatus.EndedWithoutEvent() {
		return apiErr
	}
	// An unmeasured speed rejection must remain free after the refund, even
	// when the channel has an optional rejection fee. Keep strict's policy.
	if !service.IsSpeedBillingSession(info) || c.GetBool(requestBillingUsageObservedKey) {
		service.ChargeViolationFeeIfNeeded(c, info, apiErr)
	}
	return apiErr
}

// PreserveFailedRequestBilling runs before retry selection as well as the final
// failure defer. An ambiguous completed send must never start another generation.
// A typed DNS/dial failure proves no request was submitted and remains retryable.
func PreserveFailedRequestBilling(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) *types.NewAPIError {
	if apiErr == nil {
		return nil
	}
	if !c.GetBool(requestBillingUsageObservedKey) && !c.GetBool(requestBillingDeliveryUnknownKey) {
		if common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending) {
			// A later poll's dial failure or error response cannot make an
			// earlier accepted submission unused. Only final measured usage
			// resolves the whole chain without reconciliation.
			preserveUnknownRequestBilling(c, info)
		}
		preserveUnmeasuredStreamBilling(c, info, nil)
		var dialErr *net.OpError
		var dnsErr *net.DNSError
		definitelyUnsent := common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestUnsent) ||
			errors.As(apiErr, &dnsErr) || errors.As(apiErr, &dialErr) && dialErr.Op == "dial"
		if info.RelayFormat == types.RelayFormatOpenAIRealtime && info.TargetWs == nil {
			definitelyUnsent = true // Realtime DoRequest only opens the socket; no generation was submitted.
		}
		// A cancellation before submission is unused; after an attempted send,
		// absence of response bytes is not evidence that upstream did no work.
		if !definitelyUnsent && !common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection) &&
			!c.GetBool(requestBillingDeliveryUnknownKey) && !c.GetBool(requestBillingNotSubmittedKey) && info.StreamStatus == nil &&
			common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestAttempted) &&
			(apiErr.GetErrorCode() == service.ClientGoneErrorCode || errors.Is(apiErr, context.Canceled) || errors.Is(apiErr, context.DeadlineExceeded) ||
				apiErr.GetErrorCode() == types.ErrorCodeReadResponseBodyFailed || apiErr.GetErrorCode() == types.ErrorCodeDoRequestFailed ||
				common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseDecodeFailed)) {
			preserveUnknownRequestBilling(c, info)
		}
	}
	if c.GetBool(requestBillingDeliveryUnknownKey) || (service.IsSpeedBillingSession(info) && c.GetBool(requestBillingUsageObservedKey)) {
		return types.NewError(apiErr, apiErr.GetErrorCode(), types.ErrOptionWithSkipRetry())
	}
	return apiErr
}

// An adapter can observe usage even when it cannot write the final frame.
// A failed send without a measurement must never enter the success estimator.
func consumeFailedSpeedUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) {
	if c.GetBool(requestBillingUsageObservedKey) || c.GetBool(requestBillingDeliveryUnknownKey) {
		return
	}
	measured := service.InterruptedBillingUsage(info, usage)
	if measured == nil {
		// Keep explicit rejections retryable until the outer failure defer.
		// Unknown delivery instead ends retries and releases the speed hold.
		preserveUnmeasuredStreamBilling(c, info, nil)
		return
	}
	c.Set(requestBillingUsageObservedKey, true)
	info.SpeedBillingInterrupted = true
	if info.RelayFormat == types.RelayFormatOpenAIResponses {
		postResponsesUsage(c, info, measured)
		return
	}
	postPartialTextUsage(c, info, measured)
}

// consumePartialTextStreamQuota settles observed usage from a failed upstream
// stream before the outer refund path, including a buffered nonstream response.
// Missing usage on an interrupted transport remains unknown, not confirmed free.
func consumePartialTextStreamQuota(c *gin.Context, info *relaycommon.RelayInfo, rawUsage any) {
	usage, ok := rawUsage.(*dto.Usage)
	if info == nil {
		return
	}
	if service.IsSpeedBillingSession(info) {
		consumeFailedSpeedUsage(c, info, usage)
		return
	}
	if preserveUnmeasuredStreamBilling(c, info, usage) || !ok || usage == nil {
		return
	}
	streamFailure := info.IsStream && common.GetContextKeyBool(c, constant.ContextKeyStreamErrorHandled)
	bufferedFailure := !info.IsStream && common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage)
	if !streamFailure && !bufferedFailure {
		return
	}
	c.Set(requestBillingUsageObservedKey, true)
	postPartialTextUsage(c, info, usage)
}

func postPartialTextUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) {
	containsAudio := usage.CompletionTokenDetails.AudioTokens > 0 || usage.PromptTokensDetails.AudioTokens > 0
	hasAudioPrice := ratio_setting.ContainsAudioRatio(info.OriginModelName) || ratio_setting.ContainsAudioCompletionRatio(info.OriginModelName)
	if info.RelayFormat == types.RelayFormatOpenAI && containsAudio && hasAudioPrice {
		service.PostAudioConsumeQuota(c, info, usage, nil)
		return
	}
	service.PostTextConsumeQuota(c, info, usage, nil)
}

// preserveUnmeasuredStreamBilling separates an interrupted transport without
// accounting evidence from an explicit protocol rejection or measured partial
// response. The billing session owns the mode-specific terminal decision.
func preserveUnmeasuredStreamBilling(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if info == nil || info.StreamStatus == nil {
		return false
	}
	if common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestUnsent) &&
		!common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending) {
		return false // A WebSocket handshake alone submitted no business message.
	}
	if common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete) {
		preserveUnknownRequestBilling(c, info)
		return true
	}
	if dto.HasOpenAIUsageTokens(usage) {
		if usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.UsageSemantic == "anthropic" ||
			usage.UsageSemantic == "" && info.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
			return false
		}
		// OpenAI detail/total-only snapshots prove work, but the settlement
		// path requires input/output aggregates to price it. Preserve those
		// facts for review instead of turning incomplete measurement into zero.
		preserveUnknownRequestBilling(c, info)
		return true
	}
	if info.ResponsesUsageInfo != nil && !service.IsSpeedBillingSession(info) {
		for _, tool := range info.ResponsesUsageInfo.BuiltInTools {
			if tool != nil && tool.CallCount > 0 {
				return false
			}
		}
	}
	status := info.StreamStatus.OutcomeSnapshot()
	if common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending) &&
		status.Response != relaycommon.ResponseOutcomeCompleted && status.Response != relaycommon.ResponseOutcomeIncomplete {
		preserveUnknownRequestBilling(c, info)
		return true
	}
	if common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection) {
		return false
	}
	switch status.Response {
	case relaycommon.ResponseOutcomeCompleted, relaycommon.ResponseOutcomeIncomplete:
		return false
	case relaycommon.ResponseOutcomeFailed:
		if status.ErrorCode != string(types.ErrorCodeBadResponse) && status.ErrorCode != string(types.ErrorCodeBadResponseBody) && status.ErrorCode != string(types.ErrorCodeJsonMarshalFailed) {
			return false
		}
		// Conversion/decoding failures are locally generated, not a provider
		// rejection proving the request unused.
	case relaycommon.ResponseOutcomeCancelled:
		if !info.StreamStatus.ClientGone() && service.RelayRequestCancellation(c) == nil {
			return false // An explicit provider cancellation, not client delivery loss.
		}
	}
	if status.ExpectsTerminal && status.Response == relaycommon.ResponseOutcomeUnknown &&
		status.EndReason != relaycommon.StreamEndReasonNone && service.IsSpeedBillingSession(info) {
		preserveUnknownRequestBilling(c, info)
		return true
	}
	if status.Response != relaycommon.ResponseOutcomeFailed && status.EndReason == relaycommon.StreamEndReasonDone &&
		!common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamErrorHandled) && !common.GetContextKeyBool(c, constant.ContextKeyStreamErrorHandled) &&
		!info.StreamStatus.ClientGone() && service.RelayRequestCancellation(c) == nil {
		return false
	}
	if status.EndReason == relaycommon.StreamEndReasonNone && !status.ExpectsTerminal && info.StreamStatus.APIError() == nil && service.RelayRequestCancellation(c) == nil {
		return false
	}
	preserveUnknownRequestBilling(c, info)
	return true
}

func preserveUnknownRequestBilling(c *gin.Context, info *relaycommon.RelayInfo) {
	if c.GetBool(requestBillingDeliveryUnknownKey) {
		return
	}
	c.Set(requestBillingDeliveryUnknownKey, true)
	service.PreserveUnknownBillingDelivery(info)
	if service.IsSpeedBillingSession(info) {
		return // The speed finalizer logs the frozen request ID and decision.
	}
	// The service logs any failed durable admission with the frozen request ID.
	// This diagnostic describes a review requirement, never a successful close.
	logger.LogError(c, "billing usage unavailable after upstream delivery; manual reconciliation required")
}

// WaiveEmptyStreamFailure applies only to a clean upstream end with no data
// events. Timeouts, cancellations and pending submissions stay on the existing
// reconciliation path. Never forward an untrusted non-SSE body to clients.
func WaiveEmptyStreamFailure(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if c == nil || info == nil || info.ChannelMeta == nil || !info.ChannelSetting.NoChargeEmptyFailure || !info.StreamStatus.EndedWithoutEvent() || info.StreamStatus.ClientGone() ||
		service.RelayRequestCancellation(c) != nil || common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending) ||
		common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete) || c.GetBool(requestBillingDeliveryUnknownKey) || c.GetBool(requestBillingUsageObservedKey) {
		return nil
	}
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	var opts []types.NewAPIErrorOptions
	if info.StreamStatus.WroteAfterNoEvent(c.Writer.Size()) || common.GetContextKeyBool(c, constant.ContextKeyStreamErrorHandled) || common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamErrorHandled) {
		opts = append(opts, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayUpstreamNoOutput)), types.ErrorCodeEmptyResponse, http.StatusBadGateway, opts...)
}
