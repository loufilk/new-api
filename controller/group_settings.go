package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// GetGroupSettings returns every group with everything configured on it. Usage
// counts are optional: a slow count must not block editing, so it becomes null.
func GetGroupSettings(c *gin.Context) {
	snapshot, err := model.ReadGroupSettings(c.Request.Context())
	if err != nil {
		groupCatalogError(c, err)
		return
	}
	usage, err := model.ReadGroupUsage(c.Request.Context())
	if err != nil {
		common.SysError("group usage could not be counted: " + common.MaskSensitiveLogInfo(err.Error()))
		usage = nil
	}
	common.ApiSuccess(c, gin.H{
		"revision": snapshot.Revision, "groups": snapshot.Groups, "public_lines": snapshot.PublicLines, "usage": usage,
		"visibility_grants": snapshot.VisibilityGrants, "notices": snapshot.Notices, "successors": snapshot.Successors,
		"notice_announcement": true,
	})
}

func GetGroupAccounts(c *gin.Context) {
	accounts, truncated, err := model.ListGroupAccountRules(c.Request.Context())
	if err != nil {
		groupConfigReadFailure(c)
		return
	}
	common.ApiSuccess(c, gin.H{
		"accounts": accounts, "truncated": truncated,
		"personal_rates_enabled": model.UserGroupPricingEnabled(), "atomic_account_updates": true,
	})
}

func PutGroupSettings(c *gin.Context) {
	var request struct {
		model.GroupSettings
		// The outer pointer shadows the embedded value until presence has
		// been checked. Only an explicit numeric zero means free.
		Ratio       *float64                       `json:"ratio"`
		PublicLine  *model.PublicModelLineSettings `json:"public_line"`
		Unpublish   bool                           `json:"unpublish"`
		Revision    *int64                         `json:"revision"`
		Create      bool                           `json:"create"`
		GrantUsers  []int                          `json:"grant_users"`
		RevokeUsers []int                          `json:"revoke_users"`
	}
	if !decodeGroupSettings(c, &request) || !requireGroupRevision(c, request.Revision) {
		return
	}
	if request.Ratio == nil || (request.PublicLine != nil && (request.Unpublish || request.Access != model.GroupAccessEveryone)) {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
		return
	}
	request.GroupSettings.Ratio = *request.Ratio
	if request.PublicLine != nil && !validatePublicLineModels(c, []string{request.Name}, map[string]model.PublicModelLineSettings{request.Name: *request.PublicLine}) {
		return
	}
	action := "option.group_settings.update"
	if request.Create {
		action = "option.group_settings.create"
	}
	applyGroupSettings(c, action, map[string]any{
		"group": request.Name, "ratio": *request.Ratio, "access": request.Access,
		"publish": request.PublicLine != nil, "unpublish": request.Unpublish,
		"granted": len(request.GrantUsers), "revoked": len(request.RevokeUsers),
	}, func(ctx context.Context, identity model.AuthSessionIdentity) (int64, error) {
		return model.SaveGroupSettings(ctx, *request.Revision, model.GroupSettingsUpdate{
			GroupSettings: request.GroupSettings, Create: request.Create,
			PublicLine: request.PublicLine, Unpublish: request.Unpublish,
			GrantUsers: request.GrantUsers, RevokeUsers: request.RevokeUsers,
		}, identity)
	})
}

func PutGroupRates(c *gin.Context) {
	var request struct {
		Revision *int64              `json:"revision"`
		Rates    map[string]*float64 `json:"rates"`
	}
	if !decodeGroupSettings(c, &request) || !requireGroupRevision(c, request.Revision) {
		return
	}
	rates := make(map[string]float64, len(request.Rates))
	for name, rate := range request.Rates {
		if rate == nil {
			groupSettingsError(c, model.ErrInvalidGroupSettings)
			return
		}
		rates[name] = *rate
	}
	applyGroupSettings(c, "option.group_settings.rates", map[string]any{"rates": rates}, func(ctx context.Context, identity model.AuthSessionIdentity) (int64, error) {
		return model.UpdateGroupRates(ctx, *request.Revision, rates, identity)
	})
}

func DeleteGroupSettings(c *gin.Context) {
	name := c.Query("name")
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
		return
	}
	applyGroupSettings(c, "option.group_settings.delete", map[string]any{"group": name}, func(ctx context.Context, identity model.AuthSessionIdentity) (int64, error) {
		return model.DeleteGroupSettings(ctx, revision, name, identity)
	})
}

func decodeGroupSettings(c *gin.Context, target any) bool {
	if err := common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024), target); err != nil {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
		return false
	}
	return true
}

func requireGroupRevision(c *gin.Context, revision *int64) bool {
	if revision == nil {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
	}
	return revision != nil
}

func applyGroupSettings(c *gin.Context, action string, audit map[string]any, apply func(context.Context, model.AuthSessionIdentity) (int64, error)) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || identity.UserID != c.GetInt("id") {
		groupCatalogError(c, model.ErrGroupRenamePermission)
		return
	}
	revision, err := apply(c.Request.Context(), identity)
	if err != nil {
		groupSettingsError(c, err)
		return
	}
	audit["revision"] = revision
	recordManageAudit(c, action, audit)
	common.ApiSuccess(c, gin.H{"revision": revision})
}

func groupSettingsError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidPublicModelLines):
		common.ApiErrorStatus(c, http.StatusBadRequest, model.ErrInvalidPublicModelLines)
	case errors.Is(err, model.ErrGroupExists):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("A group with this ID already exists."), gin.H{"code": "GROUP_EXISTS"})
	case errors.Is(err, model.ErrGroupMissing):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This group no longer exists. Reload the page."), gin.H{"code": "GROUP_MISSING"})
	case errors.Is(err, model.ErrGroupRenameReferencedGroup):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This group is still used by accounts, API keys, channels, plans, plugins or personal rates. Move them to another group first."), gin.H{"code": "GROUP_IN_USE"})
	case errors.Is(err, model.ErrInvalidGroupSettings):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Check the group ID, rate and access setting."))
	default:
		groupCatalogError(c, err)
	}
}

func PutGroupNotice(c *gin.Context) {
	var request struct {
		Group        string  `json:"group"`
		Level        string  `json:"level"`
		Message      *string `json:"message"`
		SuggestGroup string  `json:"suggest_group"`
		EndsAt       int64   `json:"ends_at"`
		Revision     *int64  `json:"revision"`
		Announcement *string `json:"announcement"`
	}
	if !decodeGroupSettings(c, &request) {
		return
	}
	if request.Message == nil {
		groupSettingsError(c, model.ErrInvalidGroupSettings)
		return
	}
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || identity.UserID != c.GetInt("id") {
		groupCatalogError(c, model.ErrGroupRenamePermission)
		return
	}
	notice := model.GroupNotice{Level: request.Level, Message: strings.TrimSpace(*request.Message), SuggestGroup: request.SuggestGroup, EndsAt: request.EndsAt}
	var announcement *model.GroupAnnouncement
	if request.Announcement != nil {
		if !requireGroupRevision(c, request.Revision) {
			return
		}
		announcement = &model.GroupAnnouncement{Content: *request.Announcement, Revision: *request.Revision}
	}
	if err := model.SaveGroupIncident(c.Request.Context(), request.Group, notice, announcement, identity); err != nil {
		var invalid *model.GroupAnnouncementValidationError
		if errors.As(err, &invalid) {
			common.ApiErrorStatus(c, http.StatusBadRequest, invalid.Cause)
			return
		}
		groupSettingsError(c, err)
		return
	}
	recordManageAudit(c, "option.group_settings.notice", map[string]any{"group": request.Group, "level": notice.Level, "suggest_group": notice.SuggestGroup, "ends_at": notice.EndsAt, "cleared": notice.Message == "", "announcement": announcement != nil})
	common.ApiSuccess(c, nil)
}
