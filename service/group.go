package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func GetUserUsableGroups(userGroup string) map[string]string {
	groupsCopy := setting.GetUserUsableGroupsCopy()
	if userGroup != "" {
		specialSettings, b := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get(userGroup)
		if b {
			// 处理特殊可用分组
			for specialGroup, desc := range specialSettings {
				if after, ok := strings.CutPrefix(specialGroup, "-:"); ok {
					// 移除分组
					groupToRemove := after
					delete(groupsCopy, groupToRemove)
				} else if after, ok := strings.CutPrefix(specialGroup, "+:"); ok {
					// 添加分组
					groupToAdd := after
					groupsCopy[groupToAdd] = desc
				} else {
					// 直接添加分组
					groupsCopy[specialGroup] = desc
				}
			}
		}
		// 如果userGroup不在UserUsableGroups中，返回UserUsableGroups + userGroup。
		// 描述是英文源文本，由 web 控制台翻译；管理员配置的描述原样显示。
		if _, ok := groupsCopy[userGroup]; !ok {
			groupsCopy[userGroup] = "User group"
		}
	}
	for group := range groupsCopy {
		if model.IsExclusiveGroup(group) {
			delete(groupsCopy, group)
		}
	}
	return groupsCopy
}

// GetUserUsableGroupsForUser exposes exclusive groups to their exact grants
// only. The legacy resolver intentionally excludes them from Auto/Smart even
// for users who have an explicit grant.
func GetUserUsableGroupsForUser(ctx context.Context, userID int, userGroup string) (map[string]string, error) {
	groups := GetUserUsableGroups(userGroup)
	grants, err := model.ListUserExclusiveGroups(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, group := range grants {
		if model.IsExclusiveGroup(group) && ratio_setting.ContainsGroupRatio(group) {
			groups[group] = setting.GetUsableGroupDescription(group)
		}
	}
	return groups, nil
}

func ValidateTokenGroupForUser(ctx context.Context, userID int, userGroup, tokenGroup string) error {
	if tokenGroup == "" && model.IsExclusiveGroup(userGroup) {
		// Private routes require an explicit request; empty legacy selections
		// must neither grant a group nor enroll this account implicitly.
		return ErrTokenGroupForbidden
	}
	if !model.IsExclusiveGroup(tokenGroup) {
		return ValidateTokenGroup(userGroup, tokenGroup)
	}
	if !ratio_setting.ContainsGroupRatio(tokenGroup) {
		return ErrTokenGroupDeprecated
	}
	granted, err := model.HasUserExclusiveGroup(ctx, userID, tokenGroup)
	if err != nil {
		return err
	}
	if !granted {
		return ErrTokenGroupForbidden
	}
	return nil
}

func ValidateTokenRoutingScopeForUser(ctx context.Context, userID int, userGroup string, token *model.Token) error {
	if token.UsesGroupRoutes() {
		groups, err := GetTokenEffectiveGroupsForUser(ctx, userID, userGroup, token)
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return ErrTokenGroupForbidden
		}
		return nil
	}
	if token == nil || token.Group == "auto" {
		return ValidateTokenRoutingScope(userGroup, token)
	}
	return ValidateTokenGroupForUser(ctx, userID, userGroup, token.Group)
}

func GetTokenEffectiveGroupsForUser(ctx context.Context, userID int, userGroup string, token *model.Token) ([]string, error) {
	if token.UsesGroupRoutes() {
		routes, err := token.GetGroupRoutes()
		if err != nil {
			return nil, err
		}
		return AuthorizedTokenRouteGroups(ctx, userID, userGroup, routes)
	}
	if token == nil || token.SmartRouting || token.Group == "auto" ||
		(!model.IsExclusiveGroup(token.Group) && !(token.Group == "" && model.IsExclusiveGroup(userGroup))) {
		return GetTokenEffectiveGroups(userGroup, token)
	}
	if err := ValidateTokenRoutingScopeForUser(ctx, userID, userGroup, token); err != nil {
		if errors.Is(err, ErrTokenGroupForbidden) || errors.Is(err, ErrTokenGroupDeprecated) {
			return []string{}, nil
		}
		return nil, err
	}
	return []string{token.Group}, nil
}

func GroupInUserUsableGroups(userGroup, groupName string) bool {
	_, ok := GetUserUsableGroups(userGroup)[groupName]
	return ok
}

var (
	ErrTokenGroupForbidden  = errors.New("token group is unauthorized")
	ErrTokenGroupDeprecated = errors.New("token group is unavailable")
)

// ValidateTokenGroup is the shared relay, token-editing and discovery policy.
// Empty selections inherit the user's group. Named selections use exact keys;
// administrators do not bypass this routing permission boundary.
func ValidateTokenGroup(userGroup, tokenGroup string) error {
	if tokenGroup == "" {
		return nil
	}
	if !GroupInUserUsableGroups(userGroup, tokenGroup) {
		return ErrTokenGroupForbidden
	}
	if tokenGroup != "auto" && !ratio_setting.ContainsGroupRatio(tokenGroup) {
		return ErrTokenGroupDeprecated
	}
	return nil
}

// ValidateTokenRoutingScope distinguishes an explicit manual group list from
// permission to inherit the virtual Auto group. Runtime revocation filters the
// explicit list and never falls back to global Auto when it becomes empty.
func ValidateTokenRoutingScope(userGroup string, token *model.Token) error {
	if token == nil {
		return fmt.Errorf("token is nil")
	}
	if token.Group == "auto" {
		groups, err := token.GetAutoGroups()
		if err != nil {
			return err
		}
		if len(groups) > 0 {
			if len(FilterUserTokenAutoGroups(userGroup, groups)) > 0 {
				return nil
			}
			return ErrTokenGroupForbidden
		}
	}
	return ValidateTokenGroup(userGroup, token.Group)
}

func IsUserSelectableGroup(userGroup, groupName string) bool {
	if groupName == "" || groupName == "auto" {
		return false
	}
	return GroupInUserUsableGroups(userGroup, groupName) && ratio_setting.ContainsGroupRatio(groupName)
}

// GetUserSelectableGroups returns the current authorized concrete scope, not
// the configured virtual Auto list or the token's dormant manual selection.
func GetUserSelectableGroups(userGroup string) []string {
	groups := make([]string, 0)
	for group := range GetUserUsableGroups(userGroup) {
		if IsUserSelectableGroup(userGroup, group) {
			groups = append(groups, group)
		}
	}
	sort.Strings(groups)
	return groups
}

// GetUserAutoGroup 根据用户分组获取自动分组设置
func GetUserAutoGroup(userGroup string) []string {
	autoGroups := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range setting.GetAutoGroups() {
		if !IsUserSelectableGroup(userGroup, group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		autoGroups = append(autoGroups, group)
	}
	return autoGroups
}

// FilterUserTokenAutoGroups applies current permissions before the current
// per-token limit. It intentionally does not fall back to the global Auto list.
func FilterUserTokenAutoGroups(userGroup string, groups []string) []string {
	maxCount := setting.GetMaxTokenAutoGroups()
	filtered := make([]string, 0, min(len(groups), maxCount))
	seen := make(map[string]struct{})
	for _, group := range groups {
		if !IsUserSelectableGroup(userGroup, group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		filtered = append(filtered, group)
		if len(filtered) == maxCount {
			break
		}
	}
	return filtered
}

// GetTokenEffectiveGroups mirrors TokenAuth + auto-group routing for read-only
// capability discovery. A concrete token group is authoritative; "auto" uses
// the token snapshot when present and otherwise inherits the user's global Auto
// order. An empty token group follows the user's own group, matching TokenAuth.
func GetTokenEffectiveGroups(userGroup string, token *model.Token) ([]string, error) {
	if token == nil {
		return nil, fmt.Errorf("token is nil")
	}
	if token.SmartRouting {
		return GetUserSelectableGroups(userGroup), nil
	}
	tokenGroup := token.Group
	if err := ValidateTokenRoutingScope(userGroup, token); err != nil {
		if errors.Is(err, ErrTokenGroupForbidden) || errors.Is(err, ErrTokenGroupDeprecated) {
			return []string{}, nil
		}
		return nil, err
	}
	switch tokenGroup {
	case "":
		return []string{userGroup}, nil
	case "auto":
		if token.AutoGroups == "" {
			return GetUserAutoGroup(userGroup), nil
		}
		groups, err := token.GetAutoGroups()
		if err != nil {
			return nil, err
		}
		// Legacy empty JSON snapshots inherit too, as SetupContextForToken does.
		if len(groups) == 0 {
			return GetUserAutoGroup(userGroup), nil
		}
		return FilterUserTokenAutoGroups(userGroup, groups), nil
	default:
		return []string{tokenGroup}, nil
	}
}

// GetRequestAutoGroups resolves the ordered Auto groups for the current token.
// The absence of the context value means that the token inherits the complete
// global Auto list; a present (even empty) value is an explicit token snapshot.
func GetRequestAutoGroups(c *gin.Context, userGroup string) []string {
	if common.GetContextKeyBool(c, constant.ContextKeyTokenSmartRouting) {
		groups := GetUserSelectableGroups(userGroup)
		extra, _ := common.GetContextKeyType[[]string](c, constant.ContextKeyCanvasGroups)
		for _, group := range extra {
			if ratio_setting.ContainsGroupRatio(group) && !slices.Contains(groups, group) {
				groups = append(groups, group)
			}
		}
		return groups
	}
	value, ok := common.GetContextKey(c, constant.ContextKeyTokenAutoGroups)
	if !ok {
		return GetUserAutoGroup(userGroup)
	}
	groups, ok := value.([]string)
	if !ok {
		return []string{}
	}
	if requestTokenGroupRoutes(c) != nil {
		// Authentication already kept only the groups this account may use,
		// including granted exclusive groups that Auto must never select.
		return groups
	}
	return FilterUserTokenAutoGroups(userGroup, groups)
}

// GetGroupsEnabledModels 按 groups 顺序获取各分组启用的模型并去重
func GetGroupsEnabledModels(groups []string) []string {
	seen := make(map[string]struct{})
	models := make([]string, 0)
	for _, group := range groups {
		for _, modelName := range model.GetGroupEnabledModels(group) {
			if _, ok := seen[modelName]; !ok {
				seen[modelName] = struct{}{}
				models = append(models, modelName)
			}
		}
	}
	return models
}

// GetUserGroupRatio 获取用户使用某个分组的倍率
// userGroup 用户分组
// group 需要获取倍率的分组
func GetUserGroupRatio(userGroup, group string) float64 {
	ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group)
	if ok {
		return ratio
	}
	return ratio_setting.GetGroupRatio(group)
}
