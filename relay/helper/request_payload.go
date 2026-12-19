package helper

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// RestoreRequestPayload gives a channel attempt the whole request again when
// the attempt before it kept only the settings
// (RelayInfo.ReleaseBuiltRequestPayload). It decodes the stored request body
// the way the request was decoded when it arrived; without it the attempt
// would convert, and send, a request with no messages.
func RestoreRequestPayload(c *gin.Context, info *relaycommon.RelayInfo, format types.RelayFormat) error {
	if !info.RequestPayloadReleased {
		return nil
	}
	request, err := GetAndValidateRequest(c, format)
	if err != nil {
		return err
	}
	info.Request, info.RequestPayloadReleased = request, false
	return nil
}
