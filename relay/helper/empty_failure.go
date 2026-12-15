package helper

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// The billing outcome belongs to the request; conversion evidence is only for
// the current attempt. Keep a single key definition for both layers.
const (
	RequestBillingUsageObservedKey   = "request_billing_usage_observed"
	RequestBillingDeliveryUnknownKey = "request_billing_delivery_unknown"
	EmptyStreamUnconfirmedKey        = "relay_empty_stream_unconfirmed"
)

// A converter may emit no downstream SSE after consuming upstream events.
// A closed socket, accepted submission or unmeasured work is not a free EOF.
func UnconfirmedEmptyStream(c *gin.Context, info *relaycommon.RelayInfo) bool {
	return emptyStreamCandidate(c, info) && unconfirmedSource(c)
}

func unconfirmedSource(c *gin.Context) bool {
	return c.GetBool(EmptyStreamUnconfirmedKey) ||
		common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending) ||
		common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete)
}

func emptyStreamCandidate(c *gin.Context, info *relaycommon.RelayInfo) bool {
	return c != nil && info != nil && info.ChannelMeta != nil && info.ChannelSetting.NoChargeEmptyFailure &&
		info.StreamStatus.EndedWithoutEvent() && !info.StreamStatus.ClientGone() && service.RelayRequestCancellation(c) == nil &&
		!c.GetBool(RequestBillingUsageObservedKey) && !c.GetBool(RequestBillingDeliveryUnknownKey)
}

// ShouldWaiveEmptyStreamFailure runs before an adaptor writes a synthetic
// success trailer and again at the relay boundary, before usage settlement.
func ShouldWaiveEmptyStreamFailure(c *gin.Context, info *relaycommon.RelayInfo) bool {
	return emptyStreamCandidate(c, info) && !unconfirmedSource(c)
}

// EmptyStreamFailure is called only after ShouldWaiveEmptyStreamFailure. Save
// the terminal fact immediately, including when cancellation arrives between
// classification and the next retry decision.
func EmptyStreamFailure(c *gin.Context, opts ...types.NewAPIErrorOptions) *types.NewAPIError {
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	return types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayUpstreamNoOutput)), types.ErrorCodeEmptyResponse, http.StatusBadGateway, opts...)
}

// UnconfirmedEmptyStreamError forbids a success estimate and another generation
// when the downstream stream looks empty but its upstream delivery is unknown.
func UnconfirmedEmptyStreamError(c *gin.Context) *types.NewAPIError {
	common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
	return types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayUpstreamNoOutput)), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}
