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
// configured number of billing refusals within ten seconds. Every account
// lookup is claimed per user so at most one request queries the account per
// interval (1s, 2s, 4s, capped at 5s). Once exhaustion is confirmed, other
// requests are refused from the cached decision for at most 10s after the last
// confirmation. A failed lookup does not renew that confirmation: requests are
// refused only while the last confirmation is younger than 10s, and once it is
// 10s old (or before any confirmation) requests are let through so a user who
// topped up during a database outage is not refused without bound. It also
// lets requests through at the next due check once the account has funds, when
// a window probe is accepted by billing, or when the flood stops. While it
// refuses, it cannot tell a request for a free model from the rest: the model
// name is in the body.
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
		claim, refuse := service.ClaimArrearsFloodCheck(userID, now)
		if claim {
			ctx, cancel := context.WithTimeout(c.Request.Context(), common.SpeedBillingConfigSnapshot().DBTimeout)
			account, err := lookup(ctx, userID)
			cancel()
			refuse = service.RecordArrearsFloodCheck(userID, err == nil && account.Exhausted(now.Unix()), err != nil, now)
		}
		if !refuse {
			c.Next()
			return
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
