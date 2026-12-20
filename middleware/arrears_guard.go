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
// configured number of billing refusals within ten seconds. Once an account
// lookup confirms exhaustion, the refusal decision is cached per user with
// backoff from 1s up to 5s (1s, 2s, 4s, 5s) so repeated requests do not query
// the account until the next check is due; a failed lookup keeps refusing and
// backs off if exhaustion was already confirmed in this flood, or lets the
// request through otherwise. It lets requests through again at the next due
// check once the account has funds, when a window probe is accepted by
// billing, or when the flood stops. While it refuses, it cannot tell a request
// for a free model from the rest: the model name is in the body.
func ArrearsFloodGuard() gin.HandlerFunc {
	return arrearsFloodGuard(time.Now, model.GetSpeedBillingAccount)
}

func arrearsFloodGuard(nowFn func() time.Time, lookup func(context.Context, int) (model.SpeedBillingAccount, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		now := nowFn()
		threshold := common.GetRelayAdmissionConfig().ArrearsRejectThreshold
		active, started := service.ArrearsFloodActive(userID, threshold, now)
		if !active {
			c.Next()
			return
		}
		if service.ClaimArrearsFloodCheck(userID, now) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), common.SpeedBillingConfigSnapshot().DBTimeout)
			account, err := lookup(ctx, userID)
			cancel()
			if !service.RecordArrearsFloodCheck(userID, err == nil && account.Exhausted(now.Unix()), err != nil, now) {
				c.Next()
				return
			}
		}
		probeBaseline, probing := service.ArrearsFloodProbe(userID, threshold, now)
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
