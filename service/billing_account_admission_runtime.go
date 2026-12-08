package service

import (
	"context"
	"crypto/sha256"
	"mime"
	"net/http"
	"reflect"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
)

const billingAdmissionIngressKey = "service.billing_account_admission_ingress"

type billingAdmissionContextKey struct{}
type billingAdmissionLineage struct{ _ byte }

// Private, request-local policy/body/auth evidence. No HTTP field can create it.
type billingAdmissionIngressPin struct {
	request       *gin.Context
	lineage       *billingAdmissionLineage
	policy        model.BillingAccountAdmissionPolicy
	path          string
	method        string
	requestID     string
	tokenID       int
	fingerprint   string
	unlimited     bool
	storage       common.BodyStorage
	digest        [sha256.Size]byte
	original      *dto.GeneralOpenAIRequest
	facts         scopedChatBodyFacts
	pluginsAbsent bool
}

// A native HTTP response witnesses that this checked session reached its
// configured origin. The trace is private session state, never request input or
// reservation/dispatch authority. Log emission takes an independent value copy.
type billingAccountAdmissionDispatchTrace struct {
	Version          string `json:"version"`
	PolicyRevision   int64  `json:"policy_revision"`
	WriterGeneration int64  `json:"writer_generation"`
	UpstreamOrigin   string `json:"upstream_origin"`
	ResponseReceived bool   `json:"response_received"`
}

// ConfigureBillingAccountAdmissionRuntime is startup-only and performs no DDL.
// The operator supplies the independently qualified epoch after offline drain.
func ConfigureBillingAccountAdmissionRuntime(raw string) error {
	if raw != "" && !constant.CountToken {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	return model.ConfigureBillingAccountAdmissionRuntime(raw)
}

func billingAdmissionUnavailable(c *gin.Context) *types.NewAPIError {
	return billingAccountAdmissionReservationError(c, model.ErrBillingAccountAdmissionUnavailable)
}

// PinBillingAccountAdmissionIngress runs after successful token/session auth,
// before interception, distribution, plugins or decoding. Enabled accounts use
// only bounded native Chat with wallet_only; all other invocation surfaces fail
// here, including socket/task/subscription/playground and diagnostic routes.
func PinBillingAccountAdmissionIngress(c *gin.Context) *types.NewAPIError {
	if common.GinRequestBillingMode(c).IsSpeed() {
		return nil
	}
	if !model.BillingAccountAdmissionRuntimeEnabled() {
		return nil
	}
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Request.Context().Err() != nil || c.GetInt("id") <= 0 {
		return billingAdmissionUnavailable(c)
	}
	if _, exists := c.Get(billingAdmissionIngressKey); exists {
		_, err := checkedBillingAdmissionIngress(c)
		return err
	}
	policy, err := model.BillingAccountAdmissionIngressPolicy(c.Request.Context(), c.GetInt("id"))
	if err != nil {
		return billingAdmissionUnavailable(c)
	}
	requestID, _ := c.Request.Context().Value(common.RequestIdKey).(string)
	pin := &billingAdmissionIngressPin{request: c, lineage: new(billingAdmissionLineage), policy: policy,
		path: c.FullPath(), method: c.Request.Method, requestID: requestID,
		tokenID:     common.GetContextKeyInt(c, constant.ContextKeyTokenId),
		fingerprint: model.BillingTokenFingerprint(common.GetContextKeyString(c, constant.ContextKeyTokenKey)),
		unlimited:   common.GetContextKeyBool(c, constant.ContextKeyTokenUnlimited)}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), billingAdmissionContextKey{}, pin.lineage))
	c.Set(billingAdmissionIngressKey, pin)
	if !policy.Enabled {
		return nil
	}
	// Keep ordinary non-billable discovery available, with no body/plugin work.
	if billingAdmissionReadOnlyRequest(c) {
		return nil
	}
	settings, settingsKnown := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
	if pin.path != "/v1/chat/completions" || c.Request.URL.Path != pin.path || c.Request.URL.RawQuery != "" ||
		c.Request.Method != http.MethodPost || pin.tokenID <= 0 || pin.requestID == "" ||
		c.GetString(common.RequestIdKey) != pin.requestID || common.GetContextKeyInt(c, constant.ContextKeyUserId) != policy.UserID ||
		common.GetContextKeyString(c, constant.ContextKeyTokenKey) == "" ||
		!settingsKnown || common.NormalizeBillingPreference(settings.BillingPreference) != "wallet_only" {
		return billingAdmissionUnavailable(c)
	}
	contentTypes := c.Request.Header.Values("Content-Type")
	if len(contentTypes) != 1 || len(contentTypes[0]) > 256 {
		return textReserveError("unsupported_payload")
	}
	mediaType, _, err := mime.ParseMediaType(contentTypes[0])
	if err != nil || mediaType != "application/json" {
		return textReserveError("unsupported_payload")
	}
	config.Snapshot(config.GlobalConfig, operation_setting.GetQuotaSetting(), func(q *operation_setting.QuotaSetting) operation_setting.QuotaSetting {
		pin.pluginsAbsent = true
		for _, instance := range request_plugin_setting.GetInstances() {
			if instance.Enabled {
				pin.pluginsAbsent = false
				break
			}
		}
		return *q
	})
	if !pin.pluginsAbsent {
		return billingAdmissionUnavailable(c)
	}
	storage, err := common.GetBodyStorageLimit(c, MaxScopedTextIngressBytes)
	if err != nil {
		if common.IsRequestBodyTooLargeError(err) {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		}
		return textReserveError("body_unavailable")
	}
	body, err := snapshotScopedChatBody(storage)
	if err != nil || ValidateScopedTextIngressShape(body, types.RelayFormatOpenAI) != nil {
		return textReserveError("unsupported_payload")
	}
	pin.original, pin.facts, err = decodeScopedChatBodyDTO(body)
	if err != nil {
		return textReserveError("unsupported_payload")
	}
	pin.storage, pin.digest = storage, sha256.Sum256(body)
	return nil
}

func checkedBillingAdmissionIngress(c *gin.Context) (*billingAdmissionIngressPin, *types.NewAPIError) {
	if common.GinRequestBillingMode(c).IsSpeed() {
		return nil, nil
	}
	if !model.BillingAccountAdmissionRuntimeEnabled() {
		return nil, nil
	}
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Request.Context().Err() != nil {
		return nil, billingAdmissionUnavailable(c)
	}
	raw, exists := c.Get(billingAdmissionIngressKey)
	pin, ok := raw.(*billingAdmissionIngressPin)
	if !exists || !ok || pin == nil || pin.request != c || pin.lineage == nil ||
		c.Request.Context().Value(billingAdmissionContextKey{}) != pin.lineage ||
		pin.policy.UserID != c.GetInt("id") || pin.path != c.FullPath() || pin.method != c.Request.Method ||
		pin.tokenID != common.GetContextKeyInt(c, constant.ContextKeyTokenId) ||
		pin.fingerprint != model.BillingTokenFingerprint(common.GetContextKeyString(c, constant.ContextKeyTokenKey)) ||
		pin.unlimited != common.GetContextKeyBool(c, constant.ContextKeyTokenUnlimited) {
		return nil, billingAdmissionUnavailable(c)
	}
	if pin.policy.Enabled && billingAdmissionReadOnlyRequest(c) {
		return pin, nil
	}
	if pin.policy.Enabled && (pin.original == nil || !pin.pluginsAbsent ||
		pin.requestID != c.GetString(common.RequestIdKey) || c.Request.Context().Value(common.RequestIdKey) != pin.requestID ||
		common.GetContextKeyInt(c, constant.ContextKeyUserId) != pin.policy.UserID || c.Request.URL.Path != pin.path ||
		c.Request.URL.RawQuery != "") {
		return nil, billingAdmissionUnavailable(c)
	}
	return pin, nil
}

func billingAdmissionReadOnlyRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.Method != http.MethodGet {
		return false
	}
	switch c.FullPath() {
	case "/v1/models", "/v1/models/:model", "/v1beta/models", "/v1beta/openai/models",
		"/dashboard/billing/subscription", "/v1/dashboard/billing/subscription",
		"/dashboard/billing/usage", "/v1/dashboard/billing/usage":
		return true
	}
	return false
}

// BillingAccountAdmissionRequestPluginGate consumes the ingress snapshot; it
// never consults current plugin settings after that snapshot. A selected request
// must keep the empty plan at all later stages, even if settings are changed.
func BillingAccountAdmissionRequestPluginGate(c *gin.Context, format types.RelayFormat) (bool, *types.NewAPIError) {
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || !pin.policy.Enabled {
		return false, apiErr
	}
	if format != types.RelayFormatOpenAI || !pin.pluginsAbsent {
		return false, billingAdmissionUnavailable(c)
	}
	return true, nil
}

func validBillingAdmissionChannel(c *gin.Context, info *relaycommon.RelayInfo, pin *billingAdmissionIngressPin) bool {
	if info == nil || info.ChannelMeta == nil || info.RelayFormat != types.RelayFormatOpenAI ||
		info.RelayMode != relayconstant.RelayModeChatCompletions || info.IsPlayground || info.TaskRelayInfo != nil ||
		info.UserId != pin.policy.UserID || info.TokenId != pin.tokenID || info.RequestId != pin.requestID ||
		model.BillingTokenFingerprint(info.TokenKey) != pin.fingerprint || info.TokenUnlimited != pin.unlimited ||
		common.NormalizeBillingPreference(info.UserSetting.BillingPreference) != "wallet_only" ||
		info.GetChannelType() != constant.ChannelTypeOpenAI ||
		common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeOpenAI ||
		info.GetOriginModelName() != pin.facts.model || info.GetBillingModelName() != pin.facts.model ||
		info.GetUpstreamModelName() != pin.facts.model || info.IsModelMapped || info.IsStream != pin.facts.stream ||
		!model.BillingAccountAdmissionUpstreamAllowed(billingAdmissionUpstreamOrigin(info)+"/v1/chat/completions") ||
		len(info.ParamOverride) != 0 || len(info.HeadersOverride) != 0 || len(info.RequestPluginHeaders) != 0 {
		return false
	}
	settings := info.ChannelSetting
	return settings.Proxy == "" && !settings.TLSInsecureSkipVerify && settings.TaskPluginKey == "" &&
		len(settings.TaskExtendPluginKeys) == 0 && len(settings.RequestPlugins) == 0 &&
		settings.SystemPrompt == "" && !settings.SystemPromptOverride && !settings.ThinkingToContent && !settings.ForceFormat
}

func billingAdmissionUpstreamOrigin(info *relaycommon.RelayInfo) string {
	if info == nil || info.ChannelMeta == nil {
		return ""
	}
	if info.ChannelBaseUrl == "" {
		return "https://api.openai.com"
	}
	return info.ChannelBaseUrl
}

// ValidateBillingAccountAdmissionRequest precedes every estimator/media method.
// It compares the concrete DTO with a projection of the original bounded bytes.
func ValidateBillingAccountAdmissionRequest(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || !pin.policy.Enabled {
		return apiErr
	}
	// GenRelayInfo normally defers channel metadata to the text handler. This
	// selected path must bind the distributor's authenticated native channel
	// before estimation/precharge, so initialize those local metadata here.
	if info == nil || common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeOpenAI {
		return billingAdmissionUnavailable(c)
	}
	if info.ChannelMeta == nil {
		info.InitChannelMeta(c)
	}
	if !validBillingAdmissionChannel(c, info, pin) {
		return billingAdmissionUnavailable(c)
	}
	storage, ok := common.CachedNativeBodyStorage(c)
	body, err := snapshotScopedChatBody(pin.storage)
	request, typed := info.Request.(*dto.GeneralOpenAIRequest)
	if !ok || storage != pin.storage || err != nil || sha256.Sum256(body) != pin.digest || !typed ||
		!reflect.DeepEqual(request, pin.original) {
		return textReserveError("unsupported_payload")
	}
	info.ForcePreConsume = true
	return nil
}

// Estimate only the private, already shape-checked native semantic request.
// The canonical form anticipates the native handler's stream usage option;
// the original byte length also covers an unchanged pass-through body. This
// prediction grants no send permission: final inspection uses the actual bytes
// and must revalidate even when the resulting hold need not increase.
func billingAdmissionInitialInputEstimate(c *gin.Context, info *relaycommon.RelayInfo, pin *billingAdmissionIngressPin) (int, error) {
	if c == nil || info == nil || pin == nil || pin.original == nil {
		return 0, model.ErrBillingAccountAdmissionUnavailable
	}
	body, err := snapshotScopedChatBody(pin.storage)
	if err != nil || sha256.Sum256(body) != pin.digest {
		return 0, model.ErrBillingAccountAdmissionUnavailable
	}
	wire := *pin.original
	wire.StreamOptions = nil
	if pin.facts.stream {
		wire.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
	}
	canonical, err := common.Marshal(&wire)
	if err != nil {
		return 0, err
	}
	_, meta, err := textReservationPayloadForScope(canonical, types.RelayFormatOpenAI, true)
	if err != nil {
		return 0, err
	}
	estimate, err := textReservationInputEstimate(c, info, canonical, types.RelayFormatOpenAI, meta)
	if err != nil {
		return 0, err
	}
	return max(estimate, len(body)), nil
}

// BeginBillingAccountAdmissionHTTPAttempt is called only by the final native
// sender after freezing and validating its actual bytes and client. It holds
// the session mutex and database epoch through that single HTTP Do invocation.
// The once-only completion must receive true only after that Do returns a
// nonnil response. Abort/panic cleanup passes false and cannot create a trace.
func BeginBillingAccountAdmissionHTTPAttempt(c *gin.Context, info *relaycommon.RelayInfo, body []byte, target string) (func(bool), *types.NewAPIError) {
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || !pin.policy.Enabled {
		return nil, apiErr
	}
	if !validBillingAdmissionChannel(c, info, pin) ||
		ValidateScopedTextIngressShape(body, types.RelayFormatOpenAI) != nil ||
		info.OutputReservation == nil || info.OutputReservation.Mode != "enforce" || info.OutputReservation.Status != "reserved" {
		return nil, billingAdmissionUnavailable(c)
	}
	wire, facts, err := decodeScopedChatBodyDTO(body)
	if err != nil || facts != pin.facts {
		return nil, textReserveError("unsupported_payload")
	}
	// Native Chat adds include_usage for streams. It may make no other change
	// to the original plain-text semantic body, model or output limit.
	if facts.stream && (wire.StreamOptions == nil || !wire.StreamOptions.IncludeUsage) {
		return nil, textReserveError("unsupported_payload")
	}
	original := *pin.original
	wire.StreamOptions, original.StreamOptions = nil, nil
	if !reflect.DeepEqual(wire, &original) {
		return nil, textReserveError("unsupported_payload")
	}
	session, ok := info.Billing.(*BillingSession)
	if !ok || session == nil {
		return nil, billingAdmissionUnavailable(c)
	}
	session.mu.Lock()
	if session.accountAdmission == nil || session.accountAdmission.ingress != pin || session.accountAdmission.policy != pin.policy ||
		session.accountAdmission.upstreamOrigin != billingAdmissionUpstreamOrigin(info) ||
		target != session.accountAdmission.upstreamOrigin+"/v1/chat/completions" || !model.BillingAccountAdmissionUpstreamAllowed(target) ||
		session.accountAdmission.dispatchConsumed || session.reservationUncertain || session.settlementUncertain ||
		session.settled || session.refunded || session.taskOwned || session.settlementIntent != nil ||
		session.preConsumedQuota <= 0 || session.preConsumedQuota < info.OutputReservation.EstimatedQuota ||
		session.validateBillingAccountAdmissionSelection() != nil {
		session.mu.Unlock()
		return nil, billingAdmissionUnavailable(c)
	}
	held, err := session.terminalReceiptLocked()
	if err != nil {
		session.mu.Unlock()
		return nil, billingAdmissionUnavailable(c)
	}
	release, generation, err := model.BeginBillingAccountAdmissionDispatch(c.Request.Context(), held, pin.policy)
	if err != nil {
		session.mu.Unlock()
		return nil, billingReservationRetryError(c, err)
	}
	session.accountAdmission.dispatchConsumed = true
	var once sync.Once
	return func(responseReceived bool) {
		once.Do(func() {
			if responseReceived {
				session.accountAdmission.dispatchTrace = &billingAccountAdmissionDispatchTrace{
					Version: "ordinary-wallet-v1", PolicyRevision: pin.policy.Revision,
					WriterGeneration: generation, UpstreamOrigin: session.accountAdmission.upstreamOrigin,
					ResponseReceived: true,
				}
			}
			release()
			session.mu.Unlock()
		})
	}, nil
}

func appendBillingAccountAdmissionLogTrace(info *relaycommon.RelayInfo, other *model.LogOther) {
	if info == nil || other == nil {
		return
	}
	session, ok := info.Billing.(*BillingSession)
	if !ok || session == nil || session.relayInfo != info {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if selection := session.accountAdmission; selection != nil && selection.dispatchConsumed && selection.dispatchTrace != nil {
		other.SetAdmin("account_admission", *selection.dispatchTrace)
	}
}
