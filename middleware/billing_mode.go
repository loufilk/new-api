package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type billingModeLeaseContextKey struct{}

type requestBillingModeLease struct {
	userID int
	lease  *model.BillingModeRequestLease
}

// enterRequestBillingMode runs only after server-side authentication, before
// interception, pricing, plugins or dispatch. The outer WebSocket request owns
// all of its messages; a nested relay cannot change its original generation.
func enterRequestBillingMode(c *gin.Context) (func(), bool) {
	ctx := c.Request.Context()
	if existing, ok := ctx.Value(billingModeLeaseContextKey{}).(*requestBillingModeLease); ok {
		if existing.userID != c.GetInt("id") {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgBillingModeUnavailable), "billing_mode_unavailable")
			return nil, false
		}
		return func() {
			// Nested relays share the outer owner, but may recover their own
			// upstream panic before the outer HTTP handler can observe it.
			if failure := recover(); failure != nil {
				_ = common.MarkRequestBillingUnknown(ctx, "request_panicked")
				panic(failure)
			}
		}, true
	}
	if !common.BillingHotSwitchEnabled() {
		pinned, err := common.PinRequestBillingMode(ctx, common.RequestBillingMode(ctx))
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgBillingModeUnavailable), "billing_mode_unavailable")
			return nil, false
		}
		c.Request = c.Request.WithContext(pinned)
		return func() {}, true
	}
	requestID, _ := ctx.Value(common.RequestIdKey).(string)
	if requestID == "" {
		// Internal diagnostic relays also receive a fresh server-owned identity.
		requestID = common.NewRequestId()
		ctx = context.WithValue(ctx, common.RequestIdKey, requestID)
		c.Set(common.RequestIdKey, requestID)
	}
	lease, err := model.AcquireBillingModeRequest(ctx, c.GetInt("id"), requestID)
	if err != nil {
		c.Header("Retry-After", "1")
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgBillingModeUnavailable), "billing_mode_unavailable")
		return nil, false
	}
	pinned, err := common.PinRequestBillingMode(ctx, lease.Snapshot())
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_ = lease.Release(cleanup)
		cancel()
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgBillingModeUnavailable), "billing_mode_unavailable")
		return nil, false
	}
	pinned = common.WithRequestBillingUnknownMarker(pinned, lease.MarkUnknown)
	pinned = context.WithValue(pinned, billingModeLeaseContextKey{}, &requestBillingModeLease{userID: c.GetInt("id"), lease: lease})
	c.Request = c.Request.WithContext(pinned)
	return func() {
		failure := recover()
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if failure != nil {
			_ = lease.MarkUnknown(cleanup, "request_panicked")
			panic(failure)
		}
		if err := lease.Release(cleanup); err != nil {
			common.SysError("billing mode request remains pending after release failure")
		}
	}, true
}
