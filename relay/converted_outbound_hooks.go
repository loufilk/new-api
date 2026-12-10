package relay

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// applyConvertedOutboundHooks runs only after a handler has prepared its translated JSON.
func applyConvertedOutboundHooks(c *gin.Context, info *relaycommon.RelayInfo, body []byte) ([]byte, *types.NewAPIError) {
	body, apiErr := requestplugin.Outbound(c, info, body)
	if apiErr != nil {
		return nil, apiErr
	}
	if len(info.ParamOverride) > 0 {
		var err error
		body, err = relaycommon.ApplyParamOverrideWithRelayInfo(body, info)
		if err != nil {
			return nil, newAPIErrorFromParamOverride(err)
		}
	}
	return body, requestplugin.Egress(c, info, body)
}
