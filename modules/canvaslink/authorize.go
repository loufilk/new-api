package canvaslink

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const (
	codeBytes            = 32
	minStateLength       = 16
	maxStateLength       = 128
	maxAuthorizeBody     = 8 << 10
	expiredCodeRetention = 3600
	expiredCodeSweep     = 100
)

type authorizeRequest struct {
	RedirectURI string `json:"redirect_uri"`
	State       string `json:"state"`
}

// config reports whether the signed-in member can use the canvas site.
func (h *handler) config(c *gin.Context) {
	cfg := requestConfig(c)
	respondSuccess(c, gin.H{
		"enabled":    true,
		"allowed":    cfg.groupAllowed(c.GetString("user_group")),
		"site_url":   cfg.SiteURL,
		"token_name": cfg.TokenName,
	})
}

// authorize issues a short-lived, single-use code bound to the member and to
// one allowlisted redirect URI. Only the browser session reaches this handler.
func (h *handler) authorize(c *gin.Context) {
	cfg := requestConfig(c)
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		// SessionAuth already rejects every non-session credential; this is a
		// defensive check against a misconfigured route scope.
		respondError(c, &apiError{http.StatusUnauthorized, "AUTH_SESSION_REQUIRED", "a dashboard login session is required"})
		return
	}
	if !cfg.groupAllowed(c.GetString("user_group")) {
		respondError(c, errNotAllowed)
		return
	}
	var req authorizeRequest
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, maxAuthorizeBody), &req); err != nil {
		respondError(c, errInvalidRequest)
		return
	}
	allowed, ok := cfg.redirectURLs[req.RedirectURI]
	if !ok || !validState(req.State) {
		respondError(c, errInvalidRequest)
		return
	}

	raw := make([]byte, codeBytes)
	if _, err := rand.Read(raw); err != nil {
		common.SysError(common.LogText("canvas link code generation failed: %v", err))
		respondError(c, errInternal)
		return
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	now := common.GetTimestamp()

	// Bound cleanup to one small batch per minute per admin process. Login
	// traffic should not run a second lookup/delete on every authorization.
	if previous := h.nextSweep.Load(); now >= previous && h.nextSweep.CompareAndSwap(previous, now+60) {
		var expired []string
		if err := model.DB.WithContext(c.Request.Context()).Model(&Code{}).Where("expires_at < ?", now-expiredCodeRetention).
			Limit(expiredCodeSweep).Pluck("code_hash", &expired).Error; err != nil {
			if h.sweepDiagnostics.Request("lookup", 1, 60) {
				common.SysError(common.LogText("canvas link expired code sweep lookup failed: %v", err))
			}
		} else if len(expired) > 0 {
			if err := model.DB.WithContext(c.Request.Context()).Where("code_hash IN ?", expired).Delete(&Code{}).Error; err != nil && h.sweepDiagnostics.Request("delete", 1, 60) {
				common.SysError(common.LogText("canvas link expired code sweep delete failed: %v", err))
			}
		}
	}

	record := Code{
		CodeHash:       hashCode(code),
		UserId:         identity.UserID,
		AuthVersion:    identity.UserAuthVersion,
		SessionVersion: identity.SessionVersion,
		SessionID:      identity.SessionID,
		RedirectURI:    req.RedirectURI,
		ExpiresAt:      now + cfg.CodeTTLSeconds,
		CreatedAt:      now,
	}
	if err := model.DB.WithContext(c.Request.Context()).Create(&record).Error; err != nil {
		common.SysError(common.LogText("canvas link code persistence failed for user %d: %v", identity.UserID, err))
		respondError(c, errInternal)
		return
	}

	model.RecordAuditLog(c, model.AuditLog{
		UserId: identity.UserID, Username: c.GetString("username"), ActorRole: c.GetInt("role"),
		Category: model.AuditCategorySecurity, Action: "canvas_link.authorize",
		Content: "Canvas link authorization code issued", Status: http.StatusOK, Success: true,
		Other: model.AuditOther{Op: &model.AuditOperation{Action: "canvas_link.authorize", Params: model.AuditFields{
			"redirect_uri": req.RedirectURI,
			"expires_at":   record.ExpiresAt,
		}}},
	})

	redirectTo := *allowed
	query := redirectTo.Query()
	query.Set("code", code)
	query.Set("state", req.State)
	redirectTo.RawQuery = query.Encode()
	respondSuccess(c, gin.H{"redirect_to": redirectTo.String()})
}

func (cfg Config) groupAllowed(group string) bool {
	return len(cfg.AllowedGroups) == 0 || slices.Contains(cfg.AllowedGroups, group)
}

// validState accepts 16..128 characters of the base64url alphabet.
func validState(state string) bool {
	if len(state) < minStateLength || len(state) > maxStateLength {
		return false
	}
	for _, r := range state {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func hashCode(code string) string {
	digest := sha256.Sum256([]byte(code))
	return hex.EncodeToString(digest[:])
}
