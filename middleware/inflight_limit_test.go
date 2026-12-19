package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserInFlightLimit(t *testing.T) {
	previous := common.GetRelayAdmissionConfig()
	t.Cleanup(func() { common.SetRelayAdmissionConfig(previous) })
	limit := func(general int, overrides map[int]int) {
		config := previous
		config.UserMaxInFlight, config.UserMaxInFlightOverrides = general, overrides
		common.SetRelayAdmissionConfig(config)
	}

	gin.SetMode(gin.TestMode)
	// A request stays in progress until its release channel is closed.
	type held struct {
		done    chan *httptest.ResponseRecorder
		release chan struct{}
	}
	entered := make(chan struct{})
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", int(c.Request.ContentLength))
		c.Set(common.RequestIdKey, "req-inflight")
	})
	engine.Use(UserInFlightLimit())
	relay := func(c *gin.Context) {
		if release, ok := c.Request.Context().Value(held{}).(chan struct{}); ok {
			entered <- struct{}{}
			<-release
		}
		c.Status(http.StatusNoContent)
	}
	engine.POST("/v1/chat/completions", relay)
	engine.POST("/v1/messages", relay)

	// The fake authentication above takes the user ID from the body length.
	request := func(path string, user int) *http.Request {
		return httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("u", user)))
	}
	hold := func(user int) held {
		h := held{done: make(chan *httptest.ResponseRecorder, 1), release: make(chan struct{})}
		go func() {
			recorder := httptest.NewRecorder()
			req := request("/v1/chat/completions", user)
			engine.ServeHTTP(recorder, req.WithContext(context.WithValue(req.Context(), held{}, h.release)))
			h.done <- recorder
		}()
		<-entered
		return h
	}
	finish := func(h held) {
		close(h.release)
		require.Equal(t, http.StatusNoContent, (<-h.done).Code)
	}
	send := func(path string, user int) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request(path, user))
		return recorder
	}

	// No limit yet: requests are counted all the same.
	first, second := hold(7), hold(7)
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions", 7).Code)

	limit(2, map[int]int{9: 1, 11: 0})
	refused := send("/v1/chat/completions", 7)
	assert.Equal(t, http.StatusTooManyRequests, refused.Code, "the limit finds the requests that were already running")
	assert.Equal(t, "1", refused.Header().Get("Retry-After"))
	// The client boundary gives every local 429 the same wording.
	assert.JSONEq(t, `{"error":{"message":"too many requests (request id: req-inflight)","type":"new_api_error","param":"","code":null}}`, refused.Body.String())
	claude := send("/v1/messages", 7)
	assert.Equal(t, http.StatusTooManyRequests, claude.Code)
	assert.JSONEq(t, `{"type":"error","error":{"type":"new_api_error","message":"too many requests (request id: req-inflight)"}}`, claude.Body.String())

	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions", 8).Code, "another user is not affected")

	finish(first)
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions", 7).Code, "a finished request makes room")
	finish(second)

	// Overrides: a tighter limit for one user, none for another.
	only := hold(9)
	assert.Equal(t, http.StatusTooManyRequests, send("/v1/chat/completions", 9).Code)
	finish(only)
	free := []held{hold(11), hold(11), hold(11)}
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions", 11).Code)
	for _, h := range free {
		finish(h)
	}

	userInFlight.Lock()
	assert.Empty(t, userInFlight.requests, "nothing stays counted once every request is over")
	userInFlight.Unlock()
}
