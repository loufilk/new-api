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

func writeBufferedOpenAI(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, body []byte, measured, usage *dto.Usage) (*dto.Usage, *types.NewAPIError) {
	return helper.WriteBufferedResponse(c, info, resp, body, measured, usage)
}
