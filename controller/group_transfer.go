package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func PutGroupSuccessor(c *gin.Context) {
	var request struct {
		Revision  *int64  `json:"revision"`
		Group     string  `json:"group"`
		Successor *string `json:"successor"`
		Preview   bool    `json:"preview"`
	}
	if !decodeGroupSettings(c, &request) {
		return
	}
	if request.Revision == nil || request.Successor == nil {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
		return
	}
	actor, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || actor.UserID != c.GetInt("id") {
		groupSettingsError(c, model.ErrGroupRenamePermission)
		return
	}
	result, err := model.SetGroupSuccessor(c.Request.Context(), actor, *request.Revision, request.Group, *request.Successor, request.Preview)
	if err != nil {
		groupSettingsError(c, err)
		return
	}
	if !request.Preview {
		recordManageAudit(c, "option.group_settings.successor", map[string]any{"group": request.Group, "successor": *request.Successor, "revision": result.Revision, "applied": result.Applied, "pending": result.Pending, "skipped": result.Skipped})
	}
	common.ApiSuccess(c, result)
}

func GetGroupTransfers(c *gin.Context) {
	before, err := strconv.ParseInt(c.DefaultQuery("before_id", "0"), 10, 64)
	if err != nil || before < 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	rows, err := model.ListGroupTransfers(c.Request.Context(), c.Query("group"), before)
	if err != nil {
		groupConfigReadFailure(c)
		return
	}
	common.ApiSuccess(c, rows)
}

func GetTokenTransfer(c *gin.Context) { reviewTokenTransfer(c, nil) }
func DecideTokenTransfer(c *gin.Context) {
	var decision model.TokenTransferDecision
	if err := common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &decision); err != nil ||
		decision.TransferID <= 0 || decision.ExpectedVersion <= 0 || decision.Decision != "confirm" && decision.Decision != "decline" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	reviewTokenTransfer(c, &decision)
}

func reviewTokenTransfer(c *gin.Context, decision *model.TokenTransferDecision) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || identity.UserID != c.GetInt("id") {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Unauthorized"))
		return
	}
	quote, err := model.ReviewTokenTransfer(c.Request.Context(), identity, id, decision)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, model.ErrTransferChanged), errors.Is(err, model.ErrTokenInvalid):
		common.ApiErrorStatus(c, http.StatusConflict, model.ErrTransferChanged)
		return
	case errors.Is(err, model.ErrGroupRenamePermission):
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	case err != nil:
		groupConfigReadFailure(c)
		return
	}
	if decision == nil {
		common.ApiSuccess(c, quote)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "token.transfer."+decision.Decision, map[string]any{"id": id, "transfer_id": quote.TransferID})
	common.ApiSuccess(c, gin.H{"transfer_id": quote.TransferID, "decision": decision.Decision})
}
