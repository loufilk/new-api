package canvaslink

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	secretHeader    = "X-Canvas-Link-Secret"
	maxExchangeBody = 8 << 10
)

type exchangeRequest struct {
	Code        string `json:"code"`
	RedirectURI string `json:"redirect_uri"`
}

// exchange redeems a code for the member identity and the member's canvas
// token. The raw key appears only in this server-to-server response.
func (h *handler) exchange(c *gin.Context) {
	cfg := requestConfig(c)
	db := model.DB.WithContext(c.Request.Context())
	if !cfg.secretMatches(c.GetHeader(secretHeader)) {
		if h.sweepDiagnostics.Request("invalid_secret", 1, 60) {
			common.SysLog(common.LogText("canvas link exchange rejected: invalid shared secret (ip=%s)", c.ClientIP()))
		}
		respondError(c, errUnauthorized)
		return
	}
	var req exchangeRequest
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, maxExchangeBody), &req); err != nil ||
		len(req.Code) > 128 || req.Code == "" || cfg.redirectURLs[req.RedirectURI] == nil {
		respondError(c, errInvalidCode)
		return
	}

	// The stored redirect URI is compared byte for byte here, independent of
	// the database collation. One conditional update then consumes the code,
	// so two concurrent exchanges of the same code cannot both succeed.
	now := common.GetTimestamp()
	codeHash := hashCode(req.Code)
	var record Code
	found := db.Where("code_hash = ?", codeHash).Limit(1).Find(&record)
	if found.Error != nil {
		common.SysError(common.LogText("canvas link code lookup failed: %v", found.Error))
		respondError(c, errInternal)
		return
	}
	if found.RowsAffected != 1 || record.RedirectURI != req.RedirectURI {
		common.SysLog(common.LogText("canvas link exchange rejected: invalid authorization code (ip=%s)", c.ClientIP()))
		respondError(c, errInvalidCode)
		return
	}
	consumed := db.Model(&Code{}).
		Where("code_hash = ? AND used_at = ? AND expires_at > ?", codeHash, 0, now).
		Update("used_at", now)
	if consumed.Error != nil {
		common.SysError(common.LogText("canvas link code redemption failed: %v", consumed.Error))
		respondError(c, errInternal)
		return
	}
	if consumed.RowsAffected != 1 {
		common.SysLog(common.LogText("canvas link exchange rejected: invalid authorization code (ip=%s)", c.ClientIP()))
		respondError(c, errInvalidCode)
		return
	}

	if record.UserId == 0 {
		respondError(c, errInternal)
		return
	}
	var user model.User
	err := db.Select("id", "username", "display_name", "group", "role", "status", "auth_version").
		First(&user, "id = ?", record.UserId).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		h.auditExchange(c, record.UserId, "", 0, 0, errUserDisabled)
		respondError(c, errUserDisabled)
		return
	}
	if err != nil {
		common.SysError(common.LogText("canvas link user lookup failed for user %d: %v", record.UserId, err))
		respondError(c, errInternal)
		return
	}
	if user.Status != common.UserStatusEnabled || user.Role < common.RoleCommonUser {
		h.auditExchange(c, user.Id, user.Username, user.Role, 0, errUserDisabled)
		respondError(c, errUserDisabled)
		return
	}
	// Group admission is enforced again at redemption: a member moved out of
	// an allowed group after authorizing must not receive a key.
	if !cfg.groupAllowed(user.Group) {
		h.auditExchange(c, user.Id, user.Username, user.Role, 0, errNotAllowed)
		respondError(c, errNotAllowed)
		return
	}

	token, created, apiErr := cfg.memberToken(&user, record)
	if apiErr != nil {
		h.auditExchange(c, user.Id, user.Username, user.Role, 0, apiErr)
		respondError(c, apiErr)
		return
	}
	if created {
		model.RecordAuditLog(c, model.AuditLog{
			UserId: user.Id, Username: user.Username, ActorRole: user.Role,
			Category: model.AuditCategorySecurity, Action: "canvas_link.token.create", AuthMethod: "canvas_link",
			Content: "Canvas link API token created", Status: http.StatusOK, Success: true,
			Other: model.AuditOther{Op: &model.AuditOperation{Action: "canvas_link.token.create", Params: model.AuditFields{"token_id": token.Id}}},
		})
	}
	h.auditExchange(c, user.Id, user.Username, user.Role, token.Id, nil)

	respondSuccess(c, gin.H{
		"user": gin.H{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"group":        user.Group,
			"role":         common.EffectiveUserRole(user.Role),
		},
		"token": gin.H{
			"id":   token.Id,
			"name": token.Name,
			"key":  "sk-" + token.GetFullKey(),
		},
	})
}

// secretMatches compares digests in constant time so neither the content nor
// the length of a configured secret leaks, and checks every rotation slot.
func (cfg Config) secretMatches(provided string) bool {
	if provided == "" {
		return false
	}
	providedDigest := sha256.Sum256([]byte(provided))
	matched := 0
	for _, secretDigest := range cfg.secretDigests {
		matched |= subtle.ConstantTimeCompare(providedDigest[:], secretDigest[:])
	}
	return matched == 1
}

// memberToken returns the member's bound canvas token, creating it on first
// use or after deletion. Creation reads the binding again under the owner
// lock that every token insert takes, so concurrent first exchanges issue one
// token; the token and its binding commit together.
func (cfg Config) memberToken(user *model.User, record Code) (*model.Token, bool, *apiError) {
	if record.AuthVersion <= 0 || record.SessionVersion <= 0 || record.SessionID == "" || user.AuthVersion != record.AuthVersion {
		return nil, false, errInvalidCode
	}
	key, err := common.GenerateKey()
	if err != nil {
		common.SysError(common.LogText("failed to generate token key: %s", err.Error()))
		return nil, false, errInternal
	}
	now := common.GetTimestamp()
	token := model.Token{
		UserId:              user.Id,
		Name:                cfg.TokenName,
		Key:                 key,
		Status:              common.TokenStatusEnabled,
		CreatedTime:         now,
		AccessedTime:        now,
		ExpiredTime:         -1,
		UnlimitedQuota:      true,
		AllowUserQuotaQuery: true,
		Group:               "",
		SmartRouting:        true, // Follow the member's current selectable groups instead of pinning one.
	}
	var bound *model.Token
	err = token.InsertBound(record.AuthVersion, func(tx *gorm.DB) (bool, error) {
		// The host holds namespace -> owner locks before this callback. Hold
		// the authoritative session lock too until both key reuse and creation
		// commit, so concurrent logout/revocation has a defined order.
		if common.GetTimestamp() >= record.ExpiresAt {
			return false, errInvalidCode
		}
		if err := model.ValidateAuthSessionWithTx(tx, model.AuthSessionIdentity{
			UserID: user.Id, SessionID: record.SessionID, UserAuthVersion: record.AuthVersion, SessionVersion: record.SessionVersion,
		}); err != nil {
			return false, err
		}
		if err := tx.Select("id", "username", "display_name", "group", "role", "status", "auth_version").First(user, user.Id).Error; err != nil {
			return false, err
		}
		if !cfg.groupAllowed(user.Group) {
			return false, errNotAllowed
		}
		var apiErr *apiError
		bound, apiErr = boundToken(tx, user.Id)
		if apiErr != nil {
			return false, apiErr
		}
		return bound != nil, nil
	}, func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"token_id", "updated_at"}),
		}).Create(&Binding{UserId: user.Id, TokenId: token.Id, CreatedAt: now, UpdatedAt: now}).Error
	})
	var apiErr *apiError
	switch {
	case err == nil && bound != nil:
		return bound, false, nil
	case err == nil:
		return &token, true, nil
	case errors.As(err, &apiErr):
		return nil, false, apiErr
	case errors.Is(err, model.ErrTokenLimitReached):
		return nil, false, errTokenLimit
	case errors.Is(err, model.ErrCredentialWriteUnauthorized), errors.Is(err, model.ErrUserSessionInactive), errors.Is(err, gorm.ErrRecordNotFound):
		return nil, false, errInvalidCode
	}
	// A driver error can quote the rejected row; never let it carry the key.
	common.SysError(common.LogText("canvas link token creation failed for user %d: %s", user.Id, strings.ReplaceAll(err.Error(), key, "[redacted]")))
	return nil, false, errInternal
}

// boundToken returns the member's bound token, or nil when there is no
// binding or its token was deleted. A bound token that is disabled, expired
// or exhausted is reported, not replaced.
func boundToken(db *gorm.DB, userID int) (*model.Token, *apiError) {
	binding := db.Model(&Binding{}).Select("token_id").Where("user_id = ?", userID)
	var token model.Token
	found := db.Where("id = (?) AND user_id = ?", binding, userID).Limit(1).Find(&token)
	if found.Error != nil {
		common.SysError(common.LogText("canvas link token lookup failed for user %d: %v", userID, found.Error))
		return nil, errInternal
	}
	if found.RowsAffected == 0 {
		return nil, nil
	}
	if token.EffectiveStatus(common.GetTimestamp()) != common.TokenStatusEnabled {
		return nil, errTokenUnavailable
	}
	return &token, nil
}

// auditExchange records every exchange outcome that has an identified member.
// Neither the authorization code nor the API key is ever part of the event.
func (h *handler) auditExchange(c *gin.Context, userID int, username string, role int, tokenID int, failure *apiError) {
	params := model.AuditFields{}
	status, success, content := http.StatusOK, true, "Canvas link exchange succeeded"
	if tokenID > 0 {
		params["token_id"] = tokenID
	}
	if failure != nil {
		status, success, content = failure.status, false, "Canvas link exchange rejected"
		params["failure_code"] = failure.code
	}
	model.RecordAuditLog(c, model.AuditLog{
		UserId: userID, Username: username, ActorRole: role,
		Category: model.AuditCategorySecurity, Action: "canvas_link.exchange", AuthMethod: "canvas_link",
		Content: content, Status: status, Success: success,
		Other: model.AuditOther{Op: &model.AuditOperation{Action: "canvas_link.exchange", Params: params}},
	})
}
