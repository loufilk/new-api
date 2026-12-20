package middleware

import (
	"errors"
	"net/http"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// userInFlight counts the relay requests each user has in progress. It counts
// whether or not a limit is set, so that a limit turned on under load starts
// from the requests already running.
var userInFlight = struct {
	sync.Mutex
	requests map[int]int
}{requests: make(map[int]int)}

// UserInFlightLimit bounds the relay requests one user may have in progress,
// before the body of another one is read. Without it a single client can fill
// the gateway with uploads and open streams, which is what requests per
// minute do not measure: on 2026-12-19 one account held nine in ten of ten
// thousand requests in progress. The request over the limit is answered 429.
// The count is per process, so with N instances behind a load balancer a user
// can hold up to N times the limit. A shared counter is not implemented.
func UserInFlightLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		config := common.GetRelayAdmissionConfig()
		limit, named := config.UserMaxInFlightOverrides[userID]
		if !named {
			limit = config.UserMaxInFlight
		}

		userInFlight.Lock()
		running := userInFlight.requests[userID]
		if limit > 0 && running >= limit {
			userInFlight.Unlock()
			c.Header("Retry-After", "1")
			refuseRelayRequest(c, types.NewErrorWithStatusCode(
				errors.New("too many requests in progress for this account"),
				"user_concurrency_limit_exceeded", http.StatusTooManyRequests, types.ErrOptionWithSkipRetry()))
			return
		}
		userInFlight.requests[userID] = running + 1
		userInFlight.Unlock()
		defer func() {
			userInFlight.Lock()
			if left := userInFlight.requests[userID] - 1; left > 0 {
				userInFlight.requests[userID] = left
			} else {
				delete(userInFlight.requests, userID)
			}
			userInFlight.Unlock()
		}()
		c.Next()
	}
}
