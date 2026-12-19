package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// ScopedChatReservationIngress is a dormant, native-Chat-only boundary. There
// is deliberately no environment, option, or startup path enabling it. The
// isolated fixture can exercise the private armed factory, but even that path
// rejects selected requests before routing/billing: sender, original-hold and
// transformed-DTO proofs are not wired. Never treat raw-shape validation as
// dispatch permission or replace this hard stop with ordinary fallback.
func ScopedChatReservationIngress() gin.HandlerFunc {
	return scopedChatReservationIngress(false)
}

func scopedChatReservationIngress(armed bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !armed {
			c.Next()
			return
		}
		_, selected, err := service.PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
		if err != nil {
			abortScopedChatIngress(c, http.StatusServiceUnavailable, "scoped_text_ingress_not_ready", "Scoped request processing is not ready.")
			return
		}
		if !selected {
			// Global policy and non-target requests retain the original body and
			// ordinary hook/routing chain; no classifier or body read here.
			c.Next()
			return
		}
		if abortCanceledScopedChatIngress(c) {
			return
		}
		storage, err := common.GetBodyStorageLimit(c, service.MaxScopedTextIngressBytes)
		if err != nil {
			if abortCanceledScopedChatIngress(c) {
				return
			}
			if common.IsRequestBodyTooLargeError(err) {
				abortScopedChatIngress(c, http.StatusRequestEntityTooLarge, "scoped_text_ingress_too_large", "Scoped request exceeds the decoded body limit.")
			} else if errors.Is(err, common.ErrBodyMemoryExhausted) {
				abortScopedChatIngress(c, http.StatusServiceUnavailable, "scoped_text_ingress_overloaded", "The gateway is overloaded. Retry later.")
			} else {
				abortScopedChatIngress(c, http.StatusBadRequest, "scoped_text_ingress_unreadable", "Scoped request body could not be read.")
			}
			return
		}
		// Size was checked before creating shared storage or copying cached
		// bytes. Bytes cannot materialize an unbounded disk-backed body here.
		body, err := storage.Bytes()
		if err != nil {
			abortScopedChatIngress(c, http.StatusBadRequest, "scoped_text_ingress_unreadable", "Scoped request body could not be read.")
			return
		}
		if abortCanceledScopedChatIngress(c) {
			return
		}
		if err := service.ValidateScopedTextIngressShape(body, types.RelayFormatOpenAI); err != nil {
			abortScopedChatIngress(c, http.StatusBadRequest, "scoped_text_ingress_unsupported", "Scoped request requires bounded plain-text Chat input and an explicit output limit.")
			return
		}
		// Revalidate only the frozen request lineage and authenticated identity,
		// never current settings. This is still not a sender/hold/DTO proof.
		if _, stillSelected, err := service.PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI,
			common.GetContextKeyInt(c, constant.ContextKeyUserId), common.GetContextKeyInt(c, constant.ContextKeyTokenId)); err != nil || !stillSelected {
			abortScopedChatIngress(c, http.StatusServiceUnavailable, "scoped_text_ingress_not_ready", "Scoped request processing is not ready.")
			return
		}
		abortScopedChatIngress(c, http.StatusServiceUnavailable, "scoped_text_ingress_not_ready", "Scoped request processing is not ready.")
	}
}

func abortCanceledScopedChatIngress(c *gin.Context) bool {
	if errors.Is(c.Request.Context().Err(), context.Canceled) {
		c.AbortWithStatus(statusClientClosedRequest)
		return true
	}
	return false
}

func abortScopedChatIngress(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{
		"message": message, "type": "invalid_request_error", "code": code,
	}})
}
