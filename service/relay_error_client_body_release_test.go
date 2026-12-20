package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestDecideRelayRetryStopsAfterClientBodyReleased(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newCtx := func(released bool) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if released {
			common.SetContextKey(c, constant.ContextKeyClientBodyReleased, true)
		}
		return c
	}

	err502 := types.NewErrorWithStatusCode(errors.New("bad gateway"), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway)
	channelErr := types.NewError(errors.New("channel failed"), types.ErrorCodeChannelNoAvailableKey)

	assert.Equal(t, "retry", DecideRelayRetry(newCtx(false), err502, 2).Action)
	assert.Equal(t, "retry", DecideRelayRetry(newCtx(false), channelErr, 0).Action)

	expectedStop := PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}
	assert.Equal(t, expectedStop, DecideRelayRetry(newCtx(true), err502, 2))
	assert.Equal(t, expectedStop, DecideRelayRetry(newCtx(true), channelErr, 0))
}
