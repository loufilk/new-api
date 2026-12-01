package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// SessionRelayGroupHeader names the group a session relay request is routed
// and priced with. A header works for JSON and multipart bodies alike.
const SessionRelayGroupHeader = "X-Relay-Group"

const sessionRelayPrefix = "/pg"

// SessionRelay lets a signed-in dashboard user call image and video models
// with the account's own models and wallet, without an API key. It runs after
// UserAuth and hands the rest of the chain exactly what TokenAuth would: a
// token context (an unsaved, wallet-only one, as the chat playground uses) and
// the canonical /v1 path, so routing, rate limits and billing stay unchanged.
func SessionRelay() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Management PATs must not obtain inference access through a session route.
		if c.GetBool("use_access_token") {
			abortWithOpenAiMessage(c, http.StatusForbidden, common.TranslateMessage(c, i18n.MsgRelayAccessTokenUnsupported), types.ErrorCodeAccessDenied)
			return
		}
		userID := c.GetInt("id")
		userCache, err := model.GetUserCache(userID)
		if err != nil {
			common.SysLog(common.LogText("SessionRelay GetUserCache error for user %d: %v", userID, err))
			abortWithOpenAiMessage(c, http.StatusInternalServerError, common.TranslateMessage(c, i18n.MsgDatabaseError))
			return
		}
		if userCache.Status != common.UserStatusEnabled {
			abortWithOpenAiMessage(c, http.StatusForbidden, common.TranslateMessage(c, i18n.MsgAuthUserBanned))
			return
		}
		userCache.WriteContext(c)
		// Reading a finished task must stay possible with an empty wallet.
		if c.Request.Method == http.MethodPost && userCache.Quota <= 0 {
			abortWithOpenAiMessage(c, http.StatusForbidden, common.TranslateMessage(c, i18n.MsgQuotaInsufficient), types.ErrorCodeInsufficientUserQuota)
			return
		}

		usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
		group := strings.TrimSpace(c.GetHeader(SessionRelayGroupHeader))
		if group == "" {
			group = usingGroup
		}
		if group != usingGroup && !service.GroupInUserUsableGroups(usingGroup, group) {
			abortWithOpenAiMessage(c, http.StatusForbidden, common.TranslateMessage(c, i18n.MsgDistributorGroupAccessDenied), types.ErrorCodeAccessDenied)
			return
		}
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		token := &model.Token{UserId: userID, Name: fmt.Sprintf("studio-%s", group), Group: group}
		if err := SetupContextForToken(c, token); err != nil {
			abortWithOpenAiMessage(c, http.StatusInternalServerError, common.TranslateMessage(c, i18n.MsgDatabaseError))
			return
		}
		common.SetContextKey(c, constant.ContextKeySessionRelay, true)
		if rest, ok := strings.CutPrefix(c.Request.URL.Path, sessionRelayPrefix+"/"); ok {
			c.Request.URL.Path = "/v1/" + rest
			c.Request.URL.RawPath = ""
			c.Request.RequestURI = c.Request.URL.RequestURI()
		}
		c.Next()
	}
}
