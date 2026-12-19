package middleware

import (
	"context"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// ArrearsFloodGuard refuses the requests of a user who keeps sending them
// with an exhausted account, before their bodies are read. Billing would
// refuse each of them with the same error, but only after the body, often
// megabytes, has been uploaded and parsed. The guard starts after the
// configured number of billing refusals within ten seconds, checks the cached
// account on every request, and lets requests through again as soon as the
// account has funds or the flood stops. While it refuses, it cannot tell a
// request for a free model from the rest: the model name is in the body.
func ArrearsFloodGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		now := time.Now()
		active, started := service.ArrearsFloodActive(userID, common.GetRelayAdmissionConfig().ArrearsRejectThreshold, now)
		if !active {
			c.Next()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), common.SpeedBillingConfigSnapshot().DBTimeout)
		account, err := model.GetSpeedBillingAccount(ctx, userID)
		cancel()
		if err != nil {
			c.Next()
			return
		}
		if !account.Exhausted(now.Unix()) {
			service.ClearArrearsFlood(userID)
			c.Next()
			return
		}
		probeBaseline, probing := service.ArrearsFloodProbe(userID, common.GetRelayAdmissionConfig().ArrearsRejectThreshold, now)
		if probing {
			c.Next()
			service.CompleteArrearsFloodProbe(userID, probeBaseline)
			return
		}
		if started {
			common.SysLog(common.LogText("user %d keeps sending requests with an exhausted account; refusing them before the body is read", userID))
		}

		refuseRelayRequest(c, service.ArrearsRefusalError())
	}
}

// refuseRelayRequest answers a relay request that is turned away before its
// body is read, in the error format of the API the path belongs to.
func refuseRelayRequest(c *gin.Context, refusal *types.NewAPIError) {
	path := c.Request.URL.Path
	switch {
	case strings.HasPrefix(path, "/v1/messages"):
		c.JSON(refusal.StatusCode, gin.H{"type": "error", "error": privacy.ClientClaudeError(c, refusal)})
	case strings.HasPrefix(path, "/v1beta/"), strings.HasPrefix(path, "/v1/models/"), strings.HasPrefix(path, "/v1/engines/"):
		c.JSON(refusal.StatusCode, privacy.ClientGeminiError(c, refusal))
	default:
		c.JSON(refusal.StatusCode, gin.H{"error": privacy.ClientOpenAIError(c, refusal)})
	}
	c.Abort()
}
