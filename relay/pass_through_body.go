package relay

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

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
