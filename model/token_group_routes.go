package model

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// TokenRoutingPerModel assigns each model to one of several groups.
const TokenRoutingPerModel = "per_model"

const (
	maxTokenRouteModels        = 1000
	maxTokenRouteModelNameRune = 255
)

var errTokenGroupRoutesInvalid = errors.New("token group routes are invalid")

// TokenGroupRoute is what a key may call in one of its groups. Models are the
// names assigned to this group; All additionally covers every other model the
// group serves.
type TokenGroupRoute struct {
	Group  string   `json:"group"`
	All    bool     `json:"all"`
	Models []string `json:"models"`
}

// TokenGroupRoutes keeps the owner's group order. An assigned model belongs to
// exactly one group, so its price never depends on which group answers first.
type TokenGroupRoutes []TokenGroupRoute

// storedTokenGroupRoute omits the group: entry i describes AutoGroups[i]. Group
// rename, deletion checks and cache invalidation therefore keep a single list
// of names to maintain.
type storedTokenGroupRoute struct {
	All    bool     `json:"all,omitempty"`
	Models []string `json:"models,omitempty"`
}

// Older gateways ignore routing_strategy for manual keys and decode auto_groups
// into []string. An object fails their authorization before channel selection.
// Neither an empty array nor a missing value is safe: both can inherit Auto.
// Ordinary keys retain their original array encoding, including in Redis.
type perModelGroupOrder struct {
	Groups []string `json:"per_model"`
}

func encodeTokenGroupOrder(groups []string, perModel bool) (string, error) {
	if len(groups) == 0 {
		if perModel {
			return "", errTokenGroupRoutesInvalid
		}
		return "", nil
	}
	var value any = groups
	if perModel {
		value = perModelGroupOrder{Groups: groups}
	}
	data, err := common.Marshal(value)
	return string(data), err
}

// Namespace scans do not load a complete token. Always preserve the encoding
// when renaming a group so the rewrite cannot reopen a key to older gateways.
func decodeTokenGroupOrder(raw string) ([]string, bool, error) {
	if raw == "" {
		return nil, false, nil
	}
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		var order perModelGroupOrder
		if err := common.UnmarshalJsonStr(raw, &order); err != nil || len(order.Groups) == 0 {
			return nil, true, errTokenGroupRoutesInvalid
		}
		return order.Groups, true, nil
	}
	var groups []string
	err := common.UnmarshalJsonStr(raw, &groups)
	return groups, false, err
}

func (token *Token) UsesGroupRoutes() bool {
	return token != nil && token.RoutingStrategy == TokenRoutingPerModel
}

// GetGroupRoutes returns nil for keys without per-model groups and an error for
// a per-model key whose stored lists do not describe each other.
func (token *Token) GetGroupRoutes() (TokenGroupRoutes, error) {
	if !token.UsesGroupRoutes() {
		return nil, nil
	}
	groups, err := token.GetAutoGroups()
	if err != nil {
		return nil, err
	}
	var stored []storedTokenGroupRoute
	if err := common.UnmarshalJsonStr(token.GroupRoutes, &stored); err != nil {
		return nil, errTokenGroupRoutesInvalid
	}
	if token.Group != "auto" || token.SmartRouting || token.CrossGroupRetry || len(groups) == 0 || len(groups) != len(stored) {
		return nil, errTokenGroupRoutesInvalid
	}
	routes := make(TokenGroupRoutes, len(groups))
	for i, group := range groups {
		routes[i] = TokenGroupRoute{Group: group, All: stored[i].All, Models: stored[i].Models}
	}
	// Reject partial records or duplicate owners, but do not change the scope
	// of an existing key when the administrator lowers the creation limit.
	normalized, err := NormalizeTokenGroupRoutes(routes, len(routes))
	if err != nil {
		return nil, errTokenGroupRoutesInvalid
	}
	return normalized, nil
}

// SetGroupRoutes makes the key a per-model key with these normalized routes.
func (token *Token) SetGroupRoutes(routes TokenGroupRoutes) error {
	stored := make([]storedTokenGroupRoute, len(routes))
	for i, route := range routes {
		stored[i] = storedTokenGroupRoute{All: route.All, Models: route.Models}
	}
	data, err := common.Marshal(stored)
	if err != nil {
		return err
	}
	order, err := encodeTokenGroupOrder(routes.Groups(), true)
	if err != nil {
		return err
	}
	token.AutoGroups = order
	token.Group = "auto"
	token.SmartRouting = false
	token.CrossGroupRetry = false
	token.GroupRoutes = string(data)
	token.RoutingStrategy = TokenRoutingPerModel
	return nil
}

// NormalizeTokenGroupRoutes trims names and rejects assignments that would
// leave a group empty or a model with more than one price.
func NormalizeTokenGroupRoutes(routes TokenGroupRoutes, maxGroups int) (TokenGroupRoutes, error) {
	if len(routes) == 0 {
		return nil, common.NewMessage("Please select a group")
	}
	if len(routes) > maxGroups {
		return nil, common.NewMessage("A key can use at most {{max}} groups", map[string]any{"max": maxGroups})
	}
	groups := make(map[string]bool, len(routes))
	owners := map[string]bool{}
	normalized := make(TokenGroupRoutes, 0, len(routes))
	for _, route := range routes {
		group := strings.TrimSpace(route.Group)
		if group == "" || group == "auto" || groups[group] {
			return nil, common.NewMessage("Invalid parameters")
		}
		groups[group] = true
		models := make([]string, 0, len(route.Models))
		for _, name := range route.Models {
			name = strings.TrimSpace(name)
			if name == "" || utf8.RuneCountInString(name) > maxTokenRouteModelNameRune {
				return nil, common.NewMessage("Invalid parameters")
			}
			if owners[name] {
				return nil, common.NewMessage("Model {{model}} can only use one group in the same key", map[string]any{"model": name})
			}
			owners[name] = true
			models = append(models, name)
		}
		if !route.All && len(models) == 0 {
			return nil, common.NewMessage("Select at least one model for group {{group}}", map[string]any{"group": group})
		}
		slices.Sort(models)
		normalized = append(normalized, TokenGroupRoute{Group: group, All: route.All, Models: models})
	}
	if len(owners) > maxTokenRouteModels {
		return nil, common.NewMessage("A key can assign at most {{max}} models", map[string]any{"max": maxTokenRouteModels})
	}
	return normalized, nil
}

func (routes TokenGroupRoutes) Groups() []string {
	groups := make([]string, len(routes))
	for i, route := range routes {
		groups[i] = route.Group
	}
	return groups
}

// AssignedGroup reports the group the owner chose for exactly this name.
func (routes TokenGroupRoutes) AssignedGroup(modelName string) (string, bool) {
	for _, route := range routes {
		if slices.Contains(route.Models, modelName) {
			return route.Group, true
		}
	}
	return "", false
}

// Covers reports whether the key may call modelName in this group at all, which
// is what a follow-up of a task created there needs.
func (routes TokenGroupRoutes) Covers(group, modelName string) bool {
	for _, route := range routes {
		if route.Group != group {
			continue
		}
		return route.All || slices.ContainsFunc(tokenRouteModelNames(modelName), func(name string) bool {
			return slices.Contains(route.Models, name)
		})
	}
	return false
}

// tokenRouteModelNames lists the spellings that may name an assigned model:
// exact first, then normalized as in TokenModelLimitAllows.
func tokenRouteModelNames(modelName string) []string {
	names := []string{modelName}
	for _, name := range []string{ratio_setting.FormatMatchingModelName(modelName), ratio_setting.RoutingMatchModelName(modelName)} {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// GroupFor returns the only group that may answer modelName. An assigned model
// stays in its group even while that group cannot serve it: moving it would
// change the price behind the owner's back. Other models use the first group,
// in the owner's order, that takes all models and serves the name.
//
// Each spelling is resolved completely before the next, so a separately listed
// variant is not captured by the assignment of its base model.
func (routes TokenGroupRoutes) GroupFor(modelName string, serves func(group, modelName string) (bool, error)) (string, bool, error) {
	for _, name := range tokenRouteModelNames(modelName) {
		if group, ok := routes.AssignedGroup(name); ok {
			return group, true, nil
		}
		for _, route := range routes {
			if !route.All {
				continue
			}
			ok, err := serves(route.Group, name)
			if err != nil {
				return "", false, err
			}
			if ok {
				return route.Group, true, nil
			}
		}
	}
	return "", false, nil
}

// FilterAbilities keeps the models of a listing that this key would really
// send to the listed group.
func (routes TokenGroupRoutes) FilterAbilities(abilities []AbilityWithChannel) []AbilityWithChannel {
	type target struct{ group, model string }
	served := make(map[target]bool, len(abilities))
	for _, ability := range abilities {
		served[target{ability.Group, ability.Model}] = true
	}
	owner := make(map[string]string, len(abilities))
	for _, ability := range abilities {
		if _, seen := owner[ability.Model]; seen {
			continue
		}
		group, ok := routes.AssignedGroup(ability.Model)
		if !ok {
			for _, route := range routes {
				if route.All && served[target{route.Group, ability.Model}] {
					group = route.Group
					break
				}
			}
		}
		owner[ability.Model] = group
	}
	kept := make([]AbilityWithChannel, 0, len(abilities))
	for _, ability := range abilities {
		if group := owner[ability.Model]; group != "" && group == ability.Group {
			kept = append(kept, ability)
		}
	}
	return kept
}

// GroupServesModel reports whether an enabled channel of the group lists
// exactly this model name.
func GroupServesModel(group, modelName string) (bool, error) {
	if group == "" || modelName == "" {
		return false, nil
	}
	if !common.MemoryCacheEnabled {
		var count int64
		err := liveChannelAbilities().
			Where(map[string]any{"abilities.group": group, "abilities.model": modelName}).
			Limit(1).Count(&count).Error
		return count > 0, err
	}
	if channelCacheExpired() {
		return false, ErrChannelCacheStale
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	return len(group2model2channels[group][modelName]) > 0, nil
}
