package canvaslink

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// apiError is a contract failure: HTTP status, stable code and English text.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.code + ": " + e.message }

var (
	errDisabled         = &apiError{http.StatusNotFound, "CANVAS_LINK_DISABLED", "Canvas link is not enabled"}
	errNotAllowed       = &apiError{http.StatusForbidden, "CANVAS_LINK_NOT_ALLOWED", "Your user group is not allowed to use the canvas site"}
	errInvalidRequest   = &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_REQUEST", "Invalid redirect URI or state"}
	errUnauthorized     = &apiError{http.StatusUnauthorized, "CANVAS_LINK_UNAUTHORIZED", "Invalid canvas link secret"}
	errInvalidCode      = &apiError{http.StatusBadRequest, "CANVAS_LINK_INVALID_CODE", "Invalid or expired authorization code"}
	errUserDisabled     = &apiError{http.StatusForbidden, "CANVAS_LINK_USER_DISABLED", "The account is disabled or deleted"}
	errTokenUnavailable = &apiError{http.StatusConflict, "CANVAS_LINK_TOKEN_UNAVAILABLE", "The canvas token is disabled, expired or exhausted"}
	errTokenLimit       = &apiError{http.StatusConflict, "CANVAS_LINK_TOKEN_LIMIT", "The maximum number of tokens has been reached"}
	errTextTokenOff     = &apiError{http.StatusConflict, "CANVAS_LINK_TEXT_TOKEN_DISABLED", "The text token has been turned off"}
	errInternal         = &apiError{http.StatusInternalServerError, "CANVAS_LINK_INTERNAL_ERROR", "Canvas link is temporarily unavailable, please retry"}
)

// Every canvas link response carries credentials or one-time values, so it
// must never be stored by a browser or an intermediary cache.
func respondError(c *gin.Context, err *apiError) {
	c.Header("Cache-Control", "no-store")
	common.ApiErrorStatus(c, err.status, errors.New(err.message), gin.H{"code": err.code})
	c.Abort()
}

func respondSuccess(c *gin.Context, data any) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

// requireEnabled answers CANVAS_LINK_DISABLED on every route of a disabled
// module.
func (h *handler) requireEnabled(c *gin.Context) {
	cfg, _, err := h.runtimeConfig()
	// Do not issue ordinary credentials in place of the old relay policy.
	// Already-issued keys require the separate, pre-cutover deployment gate.
	if err != nil || !cfg.Enabled || len(cfg.legacyCanvasGroups) != 0 || len(cfg.missingFields()) > 0 {
		respondError(c, errDisabled)
		return
	}
	c.Set(configContextKey, cfg)
}
