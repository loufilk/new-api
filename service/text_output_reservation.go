package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

const unsupportedGeminiOutputBound = "gemini_output_bound_unverified"

// Bind the additional wire guard to the reservation selected for this request,
// not to startup settings or mutable user/route information at dispatch. Gin
// retains this context through the HTTP retry loop; the marker is not wire data.
const scopedTextReservationStateKey = "service.scoped_text_reservation_state"

// Positive evidence for a globally prepared reservation on a configured
// target. It remains legacy even if the saved global mode changes mid-flight.
const legacyTextReservationStateKey = "service.legacy_text_reservation_state"

const unverifiedScopedTextModelTariff = "unverified_model_tariff"
const invalidScopedTextReservationBinding = "unverified_scoped_state"

// This pilot supports only direct model identity. A selected channel mapping
// may be authoritative for routing without proving tariff equivalence.
type scopedTextReservationBinding struct {
	state    *relaycommon.OutputReservationState
	model    string
	snapshot *billingexpr.BillingSnapshot
}

// Check the request-local proof before reading or changing the selected
// reservation state. A present but invalid marker is never a legacy request.
func checkedScopedTextReservation(c *gin.Context, info *relaycommon.RelayInfo, preparing bool) (scopedTextReservationBinding, *types.NewAPIError) {
	var empty scopedTextReservationBinding
	if c == nil {
		if info != nil && info.OutputReservation != nil {
			return empty, textReserveError("unsupported_transport")
		}
		return empty, nil
	}
	if raw, present := c.Get(scopedTextReservationStateKey); present {
		binding, ok := raw.(scopedTextReservationBinding)
		if !ok || binding.state == nil || binding.model == "" || info == nil ||
			info.OutputReservation != binding.state || binding.state.Mode != "enforce" {
			return empty, textReserveError(invalidScopedTextReservationBinding)
		}
		return binding, nil
	}
	if info == nil || (preparing && info.OutputReservation == nil) {
		return empty, nil
	}
	if raw, present := c.Get(legacyTextReservationStateKey); present {
		if state, ok := raw.(*relaycommon.OutputReservationState); ok && state != nil && state == info.OutputReservation {
			return empty, nil
		}
	}
	// The saved mode can change after Prepare. Ask only about the configured
	// target, not about the current mode, when proving a missing marker could
	// not accidentally take the legacy path.
	if _, targeted := selectTextOutputReservationTarget(c, info, "off"); targeted {
		return empty, textReserveError(invalidScopedTextReservationBinding)
	}
	return empty, nil
}

func PrepareTextOutputReservation(c *gin.Context, info *relaycommon.RelayInfo, meta *types.TokenCountMeta) *types.NewAPIError {
	return PrepareTextOutputReservationWithQuotaSetting(c, info, meta, operation_setting.SnapshotQuotaSetting())
}

// PrepareTextOutputReservationWithQuotaSetting uses the quota policy captured
// for the initial price. A previously prepared reservation keeps its own state.
func PrepareTextOutputReservationWithQuotaSetting(c *gin.Context, info *relaycommon.RelayInfo, meta *types.TokenCountMeta, quotaSetting operation_setting.QuotaSetting) *types.NewAPIError {
	if relayBillingMode(c, info) == common.BillingModeSpeedFirst {
		return nil // Bounded estimates reserve Redis capacity; actual usage settles later.
	}
	binding, apiErr := checkedScopedTextReservation(c, info, true)
	if apiErr != nil {
		return apiErr
	}
	if info == nil {
		return nil
	}
	mode := quotaSetting.OutputReserveMode
	scoped := binding.state != nil
	admission, admissionErr := checkedBillingAdmissionIngress(c)
	if admissionErr != nil {
		return admissionErr
	}
	if info.OutputReservation != nil {
		mode = info.OutputReservation.Mode
	} else {
		mode, scoped = selectTextOutputReservationTarget(c, info, mode)
	}
	if admission != nil && admission.policy.Enabled {
		// Account admission always covers input plus the explicit output cap,
		// independent of a live global option or the dormant pilot's targets.
		mode, scoped = "enforce", true
	}
	if mode == "" || mode == "off" {
		return nil
	}
	if mode != "observe" && mode != "enforce" {
		return textReserveError("invalid_mode")
	}
	if c == nil {
		return textReserveError("unsupported_transport")
	}
	switch info.Request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.ClaudeRequest, *dto.OpenAIResponsesRequest, *dto.GeminiChatRequest:
	default:
		if scoped {
			return textReserveError("unsupported_endpoint")
		}
		return nil
	}
	if info.OutputReservation == nil {
		state := &relaycommon.OutputReservationState{Mode: mode}
		if scoped && mode == "enforce" {
			billed := info.GetBillingModelName()
			snapshot := info.TieredBillingSnapshot
			if billed == "" || billed != info.GetOriginModelName() || (snapshot != nil && snapshot.ModelName != billed) {
				return textReserveError(unverifiedScopedTextModelTariff)
			}
			c.Set(scopedTextReservationStateKey, scopedTextReservationBinding{
				state: state, model: billed, snapshot: snapshot,
			})
		} else if _, targeted := selectTextOutputReservationTarget(c, info, "off"); targeted {
			c.Set(legacyTextReservationStateKey, state)
		}
		info.OutputReservation = state
	}
	state := info.OutputReservation
	if _, ok := info.Request.(*dto.GeneralOpenAIRequest); ok && info.RelayMode != relayconstant.RelayModeChatCompletions {
		return textReserveOutcome(info, "unsupported_endpoint")
	}
	if _, ok := info.Request.(*dto.OpenAIResponsesRequest); ok && info.RelayMode != relayconstant.RelayModeResponses {
		return textReserveOutcome(info, "unsupported_endpoint")
	}
	_, gemini := info.Request.(*dto.GeminiChatRequest)
	if mode == "enforce" && (gemini || info.RelayFormat == types.RelayFormatGemini) {
		return textReserveOutcome(info, unsupportedGeminiOutputBound)
	}
	if gemini && info.RelayMode != relayconstant.RelayModeGemini {
		return textReserveOutcome(info, "unsupported_endpoint")
	}
	if strings.HasSuffix(info.GetBillingModelName(), "search-preview") {
		return textReserveOutcome(info, "unsupported_tool_pricing")
	}
	if state.InputMultiplier == 0 {
		multiplier, err := quotaSetting.InputPreConsumeMultiplier()
		if err != nil {
			return textReserveOutcome(info, "invalid_multiplier")
		}
		state.InputMultiplier = max(1, multiplier)
	}
	if info.RelayFormat == types.RelayFormatOpenAIRealtime || info.RelayMode == relayconstant.RelayModeRealtime || c.Request != nil && strings.EqualFold(c.Request.Header.Get("Upgrade"), "websocket") {
		return textReserveOutcome(info, "unsupported_transport")
	}
	if !constant.CountToken {
		return textReserveOutcome(info, "input_estimation_disabled")
	}
	if meta == nil || meta.MaxTokens <= 0 || meta.MaxTokens > common.MaxRequestTokens {
		return textReserveOutcome(info, "explicit_output_limit_required")
	}
	state.InputEstimate = info.GetEstimatePromptTokens()
	if admission != nil && admission.policy.Enabled {
		// The selected native sender measures the final serialized body as a
		// conservative input bound. Reserve that same expected body up front,
		// including native stream usage options, instead of making every normal
		// request grow its wallet hold at dispatch. The final actual body still
		// goes through its independent estimate and durable policy recheck.
		estimate, err := billingAdmissionInitialInputEstimate(c, info, admission)
		if err != nil {
			return textReserveOutcome(info, "input_estimate_failed")
		}
		state.InputEstimate = estimate
	}
	state.OutputLimit = meta.MaxTokens
	quota, beforeGroup, err := textReservationQuote(info, state.InputEstimate, state.OutputLimit)
	if err != nil {
		return textReserveOutcome(info, "unsupported_price")
	}
	state.EstimatedQuota = quota
	state.Status = "quoted"
	if apiErr := CheckTextOutputReservationTransport(c, info); apiErr != nil {
		return apiErr
	}
	if mode == "enforce" {
		info.ForcePreConsume = true // Trusted accounts still hold funds for each in-flight request.
		applyTextReservationQuote(info, quota, beforeGroup, state.OutputLimit)
	}
	return nil
}

// CheckTextOutputReservationTransport also runs on each selected retry route.
func CheckTextOutputReservationTransport(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if relayBillingMode(c, info) == common.BillingModeSpeedFirst {
		return nil
	}
	admission, admissionErr := checkedBillingAdmissionIngress(c)
	if admissionErr != nil {
		return admissionErr
	}
	if admission != nil && admission.policy.Enabled {
		if !validBillingAdmissionChannel(c, info, admission) {
			return billingAdmissionUnavailable(c)
		}
		if session, ok := info.Billing.(*BillingSession); ok && session != nil {
			session.mu.Lock()
			consumed := session.accountAdmission == nil || session.accountAdmission.dispatchConsumed
			if session.fundedLane != nil {
				consumed = session.fundedLane.dispatched || session.fundedLane.reserveTried
			}
			session.mu.Unlock()
			if consumed {
				return billingAdmissionUnavailable(c)
			}
		}
	}
	if _, apiErr := checkedScopedTextReservation(c, info, false); apiErr != nil {
		return apiErr
	}
	if info == nil || info.OutputReservation == nil {
		return nil
	}
	apiType, ok := common.ChannelType2APIType(common.GetContextKeyInt(c, constant.ContextKeyChannelType))
	if !ok {
		return textReserveOutcome(info, "unsupported_transport")
	}
	switch apiType {
	case constant.APITypeOpenAI, constant.APITypeAnthropic:
		return nil
	case constant.APITypeGemini:
		// Billed candidate and thought tokens can be counted separately. The wire
		// cap is not a demonstrated bound on combined usage or output modalities.
		if info.OutputReservation.Mode == "enforce" {
			return textReserveOutcome(info, unsupportedGeminiOutputBound)
		}
		return nil
	}
	return textReserveOutcome(info, "unsupported_transport")
}

// ValidateTextOutputReservationHTTP inspects a copy of the final wire body
// after conversion and overrides, without modifying headers or payload.
func ValidateTextOutputReservationHTTP(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) *types.NewAPIError {
	if relayBillingMode(c, info) == common.BillingModeSpeedFirst {
		return nil
	}
	binding, apiErr := checkedScopedTextReservation(c, info, false)
	if apiErr != nil {
		return apiErr
	}
	if info == nil || info.OutputReservation == nil {
		return nil
	}
	format := info.GetFinalRequestRelayFormat()
	state := info.OutputReservation
	if state.Mode == "enforce" && format == types.RelayFormatGemini {
		return textReserveOutcome(info, unsupportedGeminiOutputBound)
	}
	if req == nil || req.GetBody == nil {
		return textReserveOutcome(info, "non_replayable_body")
	}
	body, err := req.GetBody()
	if err != nil {
		return textReserveOutcome(info, "body_unavailable")
	}
	defer body.Close()
	const maxInspectionBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(body, maxInspectionBytes+1))
	if err != nil || len(data) > maxInspectionBytes {
		return textReserveOutcome(info, "body_not_inspectable")
	}
	scoped := binding.state != nil
	// A global enforce request needs the same bounded-input eligibility as a
	// scoped one. Use the captured request mode, not a mutable live option.
	limit, meta, err := textReservationPayloadForScope(data, format, scoped || state.Mode == "enforce")
	if err != nil {
		return textReserveOutcome(info, "unsupported_payload")
	}
	if scoped && !binding.matchesFinalModel(c, info, data) {
		return textReserveOutcome(info, unverifiedScopedTextModelTariff)
	}
	if !constant.CountToken {
		return textReserveOutcome(info, "input_estimation_disabled")
	}
	estimate, err := textReservationInputEstimate(c, info, data, format, meta)
	if err != nil {
		return textReserveOutcome(info, "input_estimate_failed")
	}
	state.InputEstimate, state.OutputLimit = estimate, limit
	quota, beforeGroup, err := textReservationQuote(info, estimate, limit)
	if err != nil {
		return textReserveOutcome(info, "unsupported_price")
	}
	state.EstimatedQuota = quota
	if state.Mode == "observe" {
		return textReserveOutcome(info, "would_reserve")
	}
	if info.Billing == nil {
		info.ForcePreConsume = true
		if apiErr := PreConsumeBilling(c, quota, info); apiErr != nil {
			return apiErr
		}
	} else if err := info.Billing.ReserveBeforeSubmit(quota); err != nil {
		// A failed final revalidation may be a database/timeout error even when
		// the original hold already covers this exact body. Only a source-proven
		// shortage is a balance refusal; retain the same pre-dispatch mapping
		// used by initial/retry reservations, without a new funding fallback.
		return billingReservationRetryError(c, err)
	}
	applyTextReservationQuote(info, quota, beforeGroup, limit)
	info.FinalPreConsumedQuota = info.Billing.GetPreConsumedQuota()
	return textReserveOutcome(info, "reserved")
}

func textReservationInputEstimate(c *gin.Context, info *relaycommon.RelayInfo, data []byte, format types.RelayFormat, meta *types.TokenCountMeta) (int, error) {
	ci := *info
	ci.RelayFormat = format
	// Keep estimation-only context writes separate from legacy fallback usage.
	estimate, err := CountRequestToken(c.Copy(), meta, &ci)
	if err != nil {
		return 0, err
	}
	return max(estimate, info.GetEstimatePromptTokens(), len(data)), nil
}

func (binding scopedTextReservationBinding) matchesFinalModel(c *gin.Context, info *relaycommon.RelayInfo, data []byte) bool {
	if binding.model == "" || info.GetOriginModelName() != binding.model ||
		info.GetBillingModelName() != binding.model || info.TieredBillingSnapshot != binding.snapshot ||
		(binding.snapshot != nil && binding.snapshot.ModelName != binding.model) ||
		info.GetUpstreamModelName() != binding.model {
		return false
	}
	channelType := info.GetChannelType()
	if channelType != common.GetContextKeyInt(c, constant.ContextKeyChannelType) {
		return false
	}
	switch channelType {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeAnthropic:
		return scopedTextWireModelMatches(data, binding.model)
	default:
		// Do not infer model identity for URL/deployment or plugin routes.
		return false
	}
}

// A map or DTO cannot prove uniqueness: duplicate keys can be discarded and
// JSON struct decoding can fold keys across casing variants. Inspect decoded
// top-level keys without changing the request, and require one canonical model.
// The caller already bounds data to the existing final-inspection limit.
func scopedTextWireModelMatches(data []byte, want string) bool {
	if want == "" || !utf8.Valid(data) || strings.ContainsRune(want, utf8.RuneError) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') {
		return false
	}
	var seen bool
	var raw json.RawMessage
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || dec.Decode(&raw) != nil {
			return false
		}
		if !strings.EqualFold(key, "model") {
			continue
		}
		if seen || key != "model" {
			return false
		}
		var got string
		if json.Unmarshal(raw, &got) != nil || got != want {
			return false
		}
		seen = true
	}
	close, err := dec.Token()
	if err != nil || close != json.Delim('}') {
		return false
	}
	return seen && dec.Decode(&raw) == io.EOF
}

func textReserveError(reason string) *types.NewAPIError {
	return types.NewErrorWithStatusCode(fmt.Errorf("output reservation cannot safely cover this request (%s); supply an explicit output cap and a supported HTTP text route", reason), "output_reservation_unsupported", http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}
func textReserveOutcome(info *relaycommon.RelayInfo, reason string) *types.NewAPIError {
	// Fixed reason only. Never attach raw content, expressions or credentials.
	state := info.OutputReservation
	state.Status = reason
	if state.Mode == "enforce" && reason != "reserved" {
		return textReserveError(reason)
	}
	return nil
}
func textReservationQuote(info *relaycommon.RelayInfo, input, output int) (int, float64, error) {
	if input < 0 || output <= 0 || output > common.MaxRequestTokens {
		return 0, 0, errors.New("invalid token budget")
	}
	var beforeGroup float64
	if snap := info.TieredBillingSnapshot; snap != nil {
		cost, err := billingexpr.ReservationUpperBound(snap.ExprString, input, output)
		if err != nil {
			return 0, 0, err
		}
		beforeGroup = tieredTextReservationBeforeGroup(cost, snap.QuotaPerUnit, snap.PreConsumeMultiplier)
	} else {
		p := info.PriceData
		if p.UsePrice {
			beforeGroup = fixedTextReservationBeforeGroup(p.ModelPrice, common.QuotaPerUnit)
		} else {
			for _, coefficient := range [...]float64{p.ModelRatio, p.CompletionRatio, p.CacheRatio, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.CacheCreation12hRatio} {
				if coefficient < 0 || math.IsNaN(coefficient) || math.IsInf(coefficient, 0) {
					return 0, 0, errors.New("invalid price bound")
				}
			}
			// OpenAI read and write prefixes may overlap. The settlement engine
			// bills both and clamps only the remaining ordinary input at zero;
			// choosing the larger coefficient would underfund those requests.
			writeRatio := max(p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.CacheCreation12hRatio)
			inputRatio := max(1, p.CacheRatio+writeRatio)
			beforeGroup = ratioTextReservationBeforeGroup(input, output, inputRatio, info.OutputReservation.InputMultiplier, p.CompletionRatio, p.ModelRatio)
		}
		beforeGroup = p.ApplyOtherRatiosToFloat(beforeGroup)
	}
	if beforeGroup < 0 || math.IsNaN(beforeGroup) || math.IsInf(beforeGroup, 0) {
		return 0, 0, errors.New("invalid price bound")
	}
	ratio := info.PriceData.GroupRatioInfo.GroupRatio
	if ratio < 0 {
		return 0, 0, errors.New("invalid price bound")
	}
	quota, err := common.QuotaRoundStrict(beforeGroup * ratio)
	if err == nil && info.TieredBillingSnapshot == nil && quota == 0 && beforeGroup > 0 && ratio > 0 {
		quota = 1
	}
	return max(quota, info.PriceData.QuotaToPreConsume), beforeGroup, err
}

// The before-group arithmetic accepts only scalars. The legacy wrapper still
// selects sources, validates inputs and rounds in the original order. These
// helpers estimate a reserve from existing tariff facts, not an authoritative
// provider cost bound or authorization to hold or send.
func tieredTextReservationBeforeGroup(cost, quotaPerUnit, multiplier float64) float64 {
	return cost / 1e6 * quotaPerUnit * max(1, multiplier)
}

func fixedTextReservationBeforeGroup(price, quotaPerUnit float64) float64 {
	return price * quotaPerUnit
}

func ratioTextReservationBeforeGroup(input, output int, inputRatio, inputMultiplier, completionRatio, modelRatio float64) float64 {
	return (float64(input)*inputRatio*max(1, inputMultiplier) + float64(output)*completionRatio) * modelRatio
}

func applyTextReservationQuote(info *relaycommon.RelayInfo, quota int, beforeGroup float64, output int) {
	info.PriceData.QuotaToPreConsume = quota
	if quota > 0 {
		info.PriceData.FreeModel = false
	}
	if snap := info.TieredBillingSnapshot; snap != nil {
		snap.EstimatedCompletionTokens = output
		snap.EstimatedQuotaBeforeGroup = max(snap.EstimatedQuotaBeforeGroup, beforeGroup)
		snap.EstimatedQuotaAfterGroup = quota
	} else if info.LegacyQuotaBeforeGroup != nil {
		*info.LegacyQuotaBeforeGroup = max(*info.LegacyQuotaBeforeGroup, beforeGroup)
	}
}

func textReservationPayload(data []byte, format types.RelayFormat) (int, *types.TokenCountMeta, error) {
	return textReservationPayloadForScope(data, format, false)
}

func textReservationPayloadForScope(data []byte, format types.RelayFormat, requireBoundedControls bool) (int, *types.TokenCountMeta, error) {
	if requireBoundedControls && !textReservationWireKeysUnambiguous(data) {
		return 0, nil, errors.New("ambiguous text reservation controls")
	}
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(data, &fields); err != nil {
		return 0, nil, err
	}
	if requireBoundedControls {
		// Global and scoped enforcement must both exclude controls that can
		// introduce server-held context or work outside the local text budget.
		// These compatible-client controls can survive native conversion,
		// pass-through or parameter overrides. A text cap alone does not
		// prove a bound for the additional tool/search work or opaque vendor
		// options. Reject even null/empty forms: a map cannot tell which
		// value an upstream with different duplicate-key rules would use.
		for key := range fields {
			for _, control := range [...]string{"functions", "function_call", "search_parameters", "enable_search", "search_options", "extra_body", "mcp_servers", "container", "context_management"} {
				if strings.EqualFold(key, control) {
					return 0, nil, errors.New("unbounded text reservation control")
				}
			}
		}
	}
	for _, key := range []string{"previous_response_id", "conversation", "cachedContent", "tools", "audio", "modalities", "web_search_options", "web_search", "prompt"} {
		if raw, ok := fields[key]; ok && string(raw) != "null" && string(raw) != "[]" && string(raw) != "\"\"" {
			return 0, nil, errors.New("unbounded context or modality")
		}
	}
	for _, key := range []string{"messages", "input", "contents", "system", "systemInstruction"} {
		if raw, ok := fields[key]; ok {
			var content any
			if common.Unmarshal(raw, &content) != nil || !boundedTextReservationContent(content) {
				return 0, nil, errors.New("unsupported opaque input")
			}
		}
	}
	for _, key := range []string{"n", "best_of"} {
		if raw, ok := fields[key]; ok {
			var n int
			if common.Unmarshal(raw, &n) != nil || n != 1 {
				return 0, nil, errors.New("unsupported generation multiplicity")
			}
		}
	}
	var limits struct {
		MaxTokens           *uint `json:"max_tokens"`
		MaxCompletionTokens *uint `json:"max_completion_tokens"`
		MaxOutputTokens     *uint `json:"max_output_tokens"`
		GenerationConfig    struct {
			MaxOutputTokens *uint `json:"maxOutputTokens"`
			CandidateCount  *int  `json:"candidateCount"`
		} `json:"generationConfig"`
	}
	if err := common.Unmarshal(data, &limits); err != nil {
		return 0, nil, err
	}
	var active []*uint
	var request dto.Request
	switch format {
	case types.RelayFormatOpenAI:
		active = []*uint{limits.MaxTokens, limits.MaxCompletionTokens}
		request = &dto.GeneralOpenAIRequest{}
	case types.RelayFormatClaude:
		active = []*uint{limits.MaxTokens}
		request = &dto.ClaudeRequest{}
	case types.RelayFormatOpenAIResponses:
		active = []*uint{limits.MaxOutputTokens}
		request = &dto.OpenAIResponsesRequest{}
	case types.RelayFormatGemini:
		active = []*uint{limits.GenerationConfig.MaxOutputTokens}
		request = &dto.GeminiChatRequest{}
	default:
		return 0, nil, errors.New("unsupported final protocol")
	}
	var limit uint
	for _, p := range active {
		if p == nil {
			continue
		}
		if *p == 0 || *p > common.MaxRequestTokens {
			return 0, nil, errors.New("invalid output cap")
		}
		limit = max(limit, *p)
	}
	if limit == 0 {
		return 0, nil, errors.New("missing output cap")
	}
	if n := limits.GenerationConfig.CandidateCount; n != nil && *n != 1 {
		return 0, nil, errors.New("unsupported candidate count")
	}
	if raw, ok := fields["model"]; ok {
		var model string
		if common.Unmarshal(raw, &model) != nil || strings.HasSuffix(model, "search-preview") {
			return 0, nil, errors.New("unsupported model pricing")
		}
	}
	if err := common.Unmarshal(data, request); err != nil {
		return 0, nil, err
	}
	meta := request.GetTokenCountMeta()
	if meta == nil || len(meta.Files) != 0 {
		return 0, nil, errors.New("unsupported media input")
	}
	return int(limit), meta, nil
}

// The actual wire is sent unchanged. A decoded map/DTO may keep the last
// duplicate while a provider may keep the first, including inside content
// blocks. Validate the complete JSON tree before the estimator drops any
// duplicate, and require canonical spellings of the fields the budget inspects.
func textReservationWireKeysUnambiguous(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if !textReservationJSONValueUnambiguous(dec, 0) {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

// This is a codec walk: decoding into a map first would erase the evidence.
// A bounded depth also keeps untrusted nested input away from recursive DTO
// token estimation; ordinary off/observe requests retain their existing parser.
func textReservationJSONValueUnambiguous(dec *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := dec.Token()
	if err != nil || depth == 0 && token != json.Delim('{') {
		return false
	}
	delim, container := token.(json.Delim)
	if !container {
		return true
	}
	if delim == '[' {
		for dec.More() {
			if !textReservationJSONValueUnambiguous(dec, depth+1) {
				return false
			}
		}
		end, err := dec.Token()
		return err == nil && end == json.Delim(']')
	}
	if delim != '{' {
		return false
	}
	protected := [...]string{
		"model", "messages", "input", "contents", "system", "systemInstruction",
		"max_tokens", "max_completion_tokens", "max_output_tokens", "generationConfig", "n", "best_of",
		"previous_response_id", "conversation", "cachedContent", "tools", "audio", "modalities",
		"web_search_options", "web_search", "prompt",
		"functions", "function_call", "search_parameters", "enable_search", "search_options", "extra_body",
		"mcp_servers", "container", "context_management",
		"type", "role", "content", "text", "file_id", "file_url", "image_url",
		"fileData", "inlineData", "functionCall", "functionResponse", "thinking", "signature",
		"encrypted_content", "tool_calls", "id",
	}
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		for _, canonical := range protected {
			if !strings.EqualFold(key, canonical) {
				continue
			}
			if key != canonical {
				return false
			}
			break
		}
		if !textReservationJSONValueUnambiguous(dec, depth+1) {
			return false
		}
	}
	close, err := dec.Token()
	return err == nil && close == json.Delim('}')
}

func boundedTextReservationContent(content any) bool {
	switch c := content.(type) {
	case nil, string, bool, float64:
		return true
	case []any:
		for _, v := range c {
			if !boundedTextReservationContent(v) {
				return false
			}
		}
		return true
	case map[string]any:
		if kind, ok := c["type"].(string); ok {
			switch kind {
			case "text", "input_text", "output_text", "message":
			default:
				return false
			}
		}
		for k, v := range c {
			switch k {
			case "file_id", "file_url", "image_url", "fileData", "inlineData", "functionCall", "functionResponse", "thinking", "signature", "encrypted_content", "tool_calls", "tools", "id":
				return false
			}
			if !boundedTextReservationContent(v) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
func guardTextReservationUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) {
	if relayBillingMode(c, info) == common.BillingModeSpeedFirst {
		return
	}
	if info == nil || info.OutputReservation == nil || info.OutputReservation.Mode != "enforce" {
		return
	}
	// Use the shared context key value until the independent provider adapter
	// change is integrated. This does not mark estimates as actual usage.
	const unconfirmedUsage = constant.ContextKeyUpstreamResponseUsageUnconfirmed
	if usage == nil || !dto.HasOpenAIUsageTokens(usage) || common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) || common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete) || common.GetContextKeyBool(c, unconfirmedUsage) || usage.BillingUsage != nil && usage.BillingUsage.Estimated {
		info.OutputReservation.SettlementBlocked = true
		info.OutputReservation.Status = "actual_usage_unconfirmed"
	}
}
