package service

import (
	"context"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

// ErrTokenModelNotRouted means the key assigns no group to the model.
var ErrTokenModelNotRouted = errors.New("token has no group for this model")

// authorizedRouteGroups returns the key's groups that the account may use now,
// in the owner's order. Unlike Auto, the owner names each group explicitly, so
// an exclusive group counts when it is granted to this account.
func authorizedRouteGroups(userGroup string, grants []string, routes model.TokenGroupRoutes) []string {
	groups := make([]string, 0, len(routes))
	for _, group := range routes.Groups() {
		if !ratio_setting.ContainsGroupRatio(group) {
			continue
		}
		if model.IsExclusiveGroup(group) {
			if slices.Contains(grants, group) {
				groups = append(groups, group)
			}
		} else if IsUserSelectableGroup(userGroup, group) {
			groups = append(groups, group)
		}
	}
	return groups
}

// AuthorizedTokenRouteGroups reads the account's grants only when the key names
// an exclusive group.
func AuthorizedTokenRouteGroups(ctx context.Context, userID int, userGroup string, routes model.TokenGroupRoutes) ([]string, error) {
	var grants []string
	if slices.ContainsFunc(routes.Groups(), model.IsExclusiveGroup) {
		var err error
		if grants, err = model.ListUserExclusiveGroups(ctx, userID); err != nil {
			return nil, err
		}
	}
	return authorizedRouteGroups(userGroup, grants, routes), nil
}

// ValidateTokenGroupRoutesForSave is stricter than the relay check: a key may
// lose a group later, but it can never be saved with one it cannot use. The
// returned group names the first one refused.
func ValidateTokenGroupRoutesForSave(ctx context.Context, userID int, userGroup string, routes model.TokenGroupRoutes) (string, error) {
	groups, err := AuthorizedTokenRouteGroups(ctx, userID, userGroup, routes)
	if err != nil {
		return "", err
	}
	for _, group := range routes.Groups() {
		if !slices.Contains(groups, group) {
			return group, ErrTokenGroupForbidden
		}
	}
	return "", nil
}

// ValidateTokenGroupRoutesWithGrants checks a locked key against grants its
// caller has already read under the same group configuration version.
func ValidateTokenGroupRoutesWithGrants(userGroup string, grants []string, token *model.Token) error {
	routes, err := token.GetGroupRoutes()
	if err != nil {
		return err
	}
	if len(authorizedRouteGroups(userGroup, grants, routes)) == 0 {
		return ErrTokenGroupForbidden
	}
	return nil
}

// MaxTokenGroupRoutes is the administrator's limit on groups per key.
func MaxTokenGroupRoutes() int {
	return setting.GetMaxTokenAutoGroups()
}

func requestTokenGroupRoutes(c *gin.Context) model.TokenGroupRoutes {
	routes, _ := common.GetContextKeyType[model.TokenGroupRoutes](c, constant.ContextKeyTokenGroupRoutes)
	return routes
}

// TokenGroupRouteBindingPending reports a per-model key whose request has not
// named its model yet, so its price, limits and channels are still unknown.
func TokenGroupRouteBindingPending(c *gin.Context) bool {
	return requestTokenGroupRoutes(c) != nil && !common.GetContextKeyBool(c, constant.ContextKeyTokenRouteBound)
}

// BindTokenGroupRoute replaces the key's group list with the one group that
// answers modelName and returns it. From here on the request is an ordinary
// single-group request: channel choice, retries, limits, billing and logs all
// see only that group. The first binding of a request wins, because a task
// plugin may rewrite the model afterwards and that must not move the request to
// another price. ErrTokenModelNotRouted means that no group answers the name.
func BindTokenGroupRoute(c *gin.Context, modelName string) (string, error) {
	return bindTokenGroupRoute(c, modelName, func(routes model.TokenGroupRoutes, authorized []string) (string, bool, error) {
		return tokenGroupForModel(routes, authorized, modelName)
	})
}

func tokenGroupForModel(routes model.TokenGroupRoutes, authorized []string, modelName string) (string, bool, error) {
	return routes.GroupFor(modelName, func(group, name string) (bool, error) {
		if !slices.Contains(authorized, group) {
			return false, nil
		}
		return model.GroupServesModel(group, name)
	})
}

// BindUnavailableTokenGroupRoute separates an outage from an unknown model once
// no group answers the name. A group configured for the model keeps the request
// and reports its retryable failure; otherwise the first group that takes all
// models reports that it does not offer this one.
func BindUnavailableTokenGroupRoute(c *gin.Context, modelName string) (string, error) {
	return bindTokenGroupRoute(c, modelName, func(routes model.TokenGroupRoutes, authorized []string) (string, bool, error) {
		first := ""
		for _, route := range routes {
			if !route.All || !slices.Contains(authorized, route.Group) {
				continue
			}
			configured, err := model.HasConfiguredModelForGroups(c.Request.Context(), []string{route.Group}, modelName)
			if err != nil {
				return "", false, err
			}
			if configured {
				return route.Group, true, nil
			}
			if first == "" {
				first = route.Group
			}
		}
		return first, first != "", nil
	})
}

func bindTokenGroupRoute(c *gin.Context, modelName string, choose func(model.TokenGroupRoutes, []string) (string, bool, error)) (string, error) {
	if modelName == "" || !TokenGroupRouteBindingPending(c) {
		return common.GetContextKeyString(c, constant.ContextKeyUsingGroup), nil
	}
	guard, err := model.BeginRequestGroupConfigRead(c)
	if err != nil {
		return "", err
	}
	defer guard.Close()
	authorized := GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup))
	group, found, err := choose(requestTokenGroupRoutes(c), authorized)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrTokenModelNotRouted
	}
	if !slices.Contains(authorized, group) {
		return group, ErrTokenGroupForbidden
	}
	if err := guard.Finish(); err != nil {
		return "", err
	}
	setBoundTokenGroup(c, group)
	return group, nil
}

func setBoundTokenGroup(c *gin.Context, group string) {
	// Retries and pin checks may still hold the original Auto scope.
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{group})
	common.SetContextKey(c, constant.ContextKeyTokenGroup, group)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
	common.SetContextKey(c, constant.ContextKeyTokenRouteBound, true)
}
