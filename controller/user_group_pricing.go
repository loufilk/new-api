package controller

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func userGroupPricingAPIError(c *gin.Context, err error) {
	status, message, code := http.StatusServiceUnavailable, model.ErrUserGroupPricingUnavailable.Error(), "user_group_pricing_unavailable"
	switch {
	case errors.Is(err, common.ErrIM21RolloutLocked):
		im21RolloutLocked(c)
		return
	case errors.Is(err, model.ErrUserGroupPricingConflict):
		status, message, code = http.StatusConflict, err.Error(), "user_group_pricing_conflict"
	case errors.Is(err, model.ErrUserGroupPricingInvalid):
		status, message, code = http.StatusBadRequest, err.Error(), "invalid_user_group_pricing"
	case errors.Is(err, model.ErrUserGroupPricingPermission):
		status, message, code = http.StatusForbidden, err.Error(), "forbidden"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message, code = http.StatusNotFound, "User not found", "user_not_found"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message), gin.H{"code": code})
}

type adminGroupRate struct {
	Group          string  `json:"group"`
	InheritedRatio float64 `json:"inherited_ratio"`
	EffectiveRatio float64 `json:"effective_ratio"`
}

type adminGroupRateRule struct {
	UserID   int    `json:"user_id"`
	Group    string `json:"group"`
	Ratio    string `json:"ratio"`
	Revision int64  `json:"revision"`
	Active   bool   `json:"active"`
}

// GetUserGroupPricing returns only one selected user's billing configuration.
// This is intentionally separate from both public price feeds and the generic
// settings response, which are never allowed to cache or enumerate these rules.
func GetUserGroupPricing(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	actor, err := model.GetUserById(c.GetInt("id"), false)
	if err != nil || actor.Status != common.UserStatusEnabled || actor.Role != common.RoleRootUser {
		userGroupPricingAPIError(c, model.ErrUserGroupPricingPermission)
		return
	}
	userID, err := strconv.Atoi(c.Query("user_id"))
	if err != nil || userID <= 0 {
		userGroupPricingAPIError(c, model.ErrUserGroupPricingInvalid)
		return
	}
	guard, ok := beginControllerGroupConfigRead(c)
	if !ok {
		return
	}
	defer guard.Close()
	target, err := model.GetUserById(userID, false)
	if err != nil {
		userGroupPricingAPIError(c, err)
		return
	}
	policy, err := model.GetUserGroupPricing(c.Request.Context(), userID)
	if err != nil {
		userGroupPricingAPIError(c, err)
		return
	}
	enabled := model.UserGroupPricingEnabled()
	usable, err := service.GetUserUsableGroupsForUser(c.Request.Context(), userID, target.Group)
	if err != nil {
		userGroupPricingAPIError(c, err)
		return
	}
	available := make([]adminGroupRate, 0, len(usable))
	for group := range usable {
		if group == "auto" || group == "all" || !ratio_setting.ContainsGroupRatio(group) {
			continue
		}
		quote := policy.ResolveGroupRatio(target.Group, group)
		rate := adminGroupRate{Group: group, InheritedRatio: quote.InheritedGroupRatio, EffectiveRatio: quote.GroupRatio}
		if !enabled {
			rate.EffectiveRatio = rate.InheritedRatio
		}
		available = append(available, rate)
	}
	slices.SortFunc(available, func(a, b adminGroupRate) int {
		if a.Group < b.Group {
			return -1
		}
		if a.Group > b.Group {
			return 1
		}
		return 0
	})
	rules := make([]adminGroupRateRule, 0, len(policy.Ratios))
	for group, ratio := range policy.Ratios {
		_, allowed := usable[group]
		rules = append(rules, adminGroupRateRule{UserID: userID, Group: group, Ratio: strconv.FormatFloat(ratio, 'f', -1, 64), Revision: policy.Revision, Active: enabled && allowed && ratio_setting.ContainsGroupRatio(group)})
	}
	slices.SortFunc(rules, func(a, b adminGroupRateRule) int {
		if a.Group < b.Group {
			return -1
		}
		if a.Group > b.Group {
			return 1
		}
		return 0
	})
	if !finishControllerGroupConfigRead(c, guard) {
		return
	}
	common.ApiSuccess(c, gin.H{"user_id": userID, "revision": policy.Revision, "enabled": enabled, "rules": rules, "available_groups": available})
}

func UpdateUserGroupPricing(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || identity.UserID != c.GetInt("id") {
		userGroupPricingAPIError(c, model.ErrUserGroupPricingPermission)
		return
	}
	if !common.IM21RolloutActive() {
		im21RolloutLocked(c)
		return
	}
	var request struct {
		UserID           int             `json:"user_id"`
		Group            string          `json:"group"`
		Ratio            json.RawMessage `json:"ratio"`
		ExpectedRevision *int64          `json:"expected_revision"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	if err != nil || common.Unmarshal(body, &request) != nil || request.ExpectedRevision == nil || len(request.Ratio) == 0 {
		userGroupPricingAPIError(c, model.ErrUserGroupPricingInvalid)
		return
	}
	ratio, err := parseRateEdit(request.Ratio)
	if err != nil {
		userGroupPricingAPIError(c, err)
		return
	}
	requestID := c.GetString(common.RequestIdKey)
	if requestID == "" {
		requestID = common.NewRequestId()
	}
	result, err := model.SaveUserGroupPricing(c.Request.Context(), identity, request.UserID, model.UserGroupPricingUpdate{
		Group: request.Group, Ratio: ratio, ExpectedRevision: *request.ExpectedRevision, RequestID: requestID,
	})
	if err != nil {
		userGroupPricingAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"user_id": result.UserID, "revision": result.Revision, "enabled": model.UserGroupPricingEnabled()})
}

// A missing ratio must never be interpreted as an instruction to remove it.
func parseRateEdit(raw json.RawMessage) (*float64, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	var s string
	if len(raw) == 0 || common.Unmarshal(raw, &s) != nil {
		return nil, model.ErrUserGroupPricingInvalid
	}
	value, err := model.ParsePersonalGroupRatio(s)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func PutGroupAccount(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || identity.UserID != c.GetInt("id") {
		groupCatalogError(c, model.ErrGroupRenamePermission)
		return
	}
	if !common.IM21RolloutActive() {
		im21RolloutLocked(c)
		return
	}
	id, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || id <= 0 {
		groupCatalogError(c, model.ErrInvalidGroupCatalog)
		return
	}
	var body struct {
		Revision        *int64   `json:"revision"`
		Groups          []string `json:"groups"`
		PricingRevision *int64   `json:"pricing_revision"`
		Rates           []struct {
			Group string          `json:"group"`
			Ratio json.RawMessage `json:"ratio"`
		} `json:"rates"`
	}
	if !decodeGroupSettings(c, &body) || !requireGroupRevision(c, body.Revision) {
		return
	}
	update := model.GroupAccountUpdate{Revision: body.Revision, Groups: body.Groups, RequestID: c.GetString(common.RequestIdKey)}
	if len(body.Rates) > 0 {
		if body.PricingRevision == nil || len(body.Rates) > 200 {
			userGroupPricingAPIError(c, model.ErrUserGroupPricingInvalid)
			return
		}
		update.PricingRevision = *body.PricingRevision
		if update.RequestID == "" {
			update.RequestID = common.NewRequestId()
		}
		for _, item := range body.Rates {
			ratio, err := parseRateEdit(item.Ratio)
			if err != nil {
				userGroupPricingAPIError(c, err)
				return
			}
			update.Rates = append(update.Rates, model.PersonalRateChange{Group: item.Group, Ratio: ratio})
		}
	}
	result, err := model.SaveGroupAccount(c.Request.Context(), identity, id, update)
	if err != nil {
		if errors.Is(err, model.ErrInvalidGroupCatalog) || errors.Is(err, model.ErrGroupRenamePermission) || errors.Is(err, model.ErrGroupConfigChanged) {
			groupCatalogError(c, err)
		} else {
			userGroupPricingAPIError(c, err)
		}
		return
	}
	response := gin.H{"revision": result.Revision}
	if result.Pricing != nil {
		response["pricing_revision"] = result.Pricing.Revision
	}
	if update.Groups != nil {
		recordManageAuditFor(c, id, "option.group_entitlements.replace", map[string]any{"revision": result.Revision, "groups": result.Groups})
	}
	common.ApiSuccess(c, response)
}
