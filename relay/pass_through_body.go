package relay

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// Pass-through routes send the replayable body. Their attempt-local model
// and stream options need a private envelope, not a second conversation.
// Converters which may mutate nested data must still get a deep copy.
func copyTextAttempt[T dto.ClaudeRequest | dto.GeneralOpenAIRequest | dto.OpenAIResponsesRequest](src *T, readOnlyContent bool) (*T, error) {
	if src == nil || !readOnlyContent {
		return common.DeepCopy(src)
	}
	attempt := *src
	return &attempt, nil
}

// preparePassThroughBody returns the client's own body for a pass-through
// channel. Only the channel's parameter overrides still change it. The caller
// closes the returned closer once the upstream request is done.
func preparePassThroughBody(c *gin.Context, info *relaycommon.RelayInfo) (common.ReplayableBody, io.Closer, *types.NewAPIError) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if len(info.ParamOverride) == 0 {
		if apiErr := requestplugin.PassThrough(c, info, storage); apiErr != nil {
			return nil, nil, apiErr
		}
		body := common.NewReplayableBodyReader(storage)
		return body, io.NopCloser(body), nil
	}

	jsonData, err := storage.Bytes()
	if err != nil {
		return nil, nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
	if err != nil {
		return nil, nil, newAPIErrorFromParamOverride(err)
	}
	if apiErr := requestplugin.PassThroughBody(c, info, jsonData); apiErr != nil {
		return nil, nil, apiErr
	}
	logger.LogDebug(c, "pass-through request body after param override: %s", jsonData)
	body, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	return body, closer, nil
}
