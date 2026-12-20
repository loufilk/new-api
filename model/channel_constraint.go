package model

import (
	"context"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/model_setting"
)

var responsesWebSocketEligibilityFilters = []dto.ChannelFilter{
	{Kind: dto.FilterRequestPath, RequestPath: "/v1/responses"},
	{Kind: dto.FilterResponsesWebSocket},
}

var filterEvalOrder = []dto.ChannelFilterKind{
	dto.FilterRequestPath,
	dto.FilterTaskPluginEndpoint,
	dto.FilterTaskPluginIdentity,
	dto.FilterResponsesWebSocket,
}

// ChannelSatisfiesFilters reports whether ch passes every filter.
// On false, it returns the first violated filter in filterEvalOrder for error
// attribution.
func ChannelSatisfiesFilters(ch *Channel, modelName string, filters []dto.ChannelFilter) (bool, dto.ChannelFilterKind) {
	if ch == nil {
		return false, ""
	}
	for _, kind := range filterEvalOrder {
		for _, filter := range filters {
			if filter.Kind != kind {
				continue
			}
			if !channelMatchesFilter(ch, modelName, filter, filters) {
				return false, kind
			}
		}
	}
	return true, ""
}

// filterCandidateIDs applies filters to a cached candidate id list.
// Caller must hold channelSyncLock (read lock). The input slice is never mutated.
// A missing id in channelsIDM is kept for request_path (downstream consistency
// error) and dropped for the other filters.
func filterCandidateIDs(ids []int, modelName string, filters []dto.ChannelFilter) (kept []int, emptiedBy dto.ChannelFilterKind) {
	if len(ids) == 0 {
		return ids, ""
	}
	kept = ids
	for _, kind := range filterEvalOrder {
		kindFilters := filtersByKind(filters, kind)
		if len(kindFilters) == 0 {
			continue
		}
		next := make([]int, 0, len(kept))
		for _, id := range kept {
			channel, exists := channelsIDM[id]
			if candidatePassesKindFilters(channel, exists, modelName, kind, kindFilters, filters) {
				next = append(next, id)
			}
		}
		if len(kept) > 0 && len(next) == 0 {
			return next, kind
		}
		kept = next
	}
	return kept, ""
}

func filtersByKind(filters []dto.ChannelFilter, kind dto.ChannelFilterKind) []dto.ChannelFilter {
	var matched []dto.ChannelFilter
	for _, filter := range filters {
		if filter.Kind == kind {
			matched = append(matched, filter)
		}
	}
	return matched
}

func candidatePassesKindFilters(ch *Channel, exists bool, modelName string, kind dto.ChannelFilterKind, kindFilters, filters []dto.ChannelFilter) bool {
	if kind == dto.FilterRequestPath && !exists {
		return true
	}
	if !exists || ch == nil {
		return false
	}
	for _, filter := range kindFilters {
		if !channelMatchesFilter(ch, modelName, filter, filters) {
			return false
		}
	}
	return true
}

func channelMatchesFilter(ch *Channel, modelName string, filter dto.ChannelFilter, filters []dto.ChannelFilter) bool {
	switch filter.Kind {
	case dto.FilterRequestPath:
		if filter.RequestPath == "" {
			return true
		}
		if ch.Type == constant.ChannelTypeCodex {
			// A plugin can execute an endpoint it declares for this channel type
			// instead of the builtin adaptor; leave its decision to the plugin filters.
			for _, f := range filters {
				if (f.Kind == dto.FilterTaskPluginEndpoint && !f.TaskPluginRelayOnly || f.Kind == dto.FilterTaskPluginIdentity && f.TaskPluginKey != "") && slices.Contains(f.TaskPluginChannelTypes, ch.Type) {
					return true
				}
			}
			path := filter.RequestPath
			if path == "/v1/chat/completions" || path == "/v1/messages" || relayconstant.IsPlaygroundChatPath(path) {
				global := model_setting.GetGlobalSettings()
				return !global.PassThroughRequestEnabled && !ch.GetSetting().PassThroughBodyEnabled &&
					global.ChatCompletionsToResponsesPolicy.Matches(ch.Id, ch.Type, modelName)
			}
			switch path {
			case "/v1/completions", "/v1/images/generations", "/v1/images/edits", "/v1/embeddings", "/v1/rerank", "/v1/audio/speech", "/v1/audio/transcriptions", "/v1/audio/translations":
				return false
			}
		}
		if !constant.IsAdvancedCustomChannel(ch.Type) {
			return true
		}
		config := ch.GetOtherSettings().AdvancedCustom
		return config != nil && config.SupportsPathForModel(filter.RequestPath, modelName)
	case dto.FilterTaskPluginIdentity:
		if filter.TaskPluginKey == "" {
			return ch.Type != constant.ChannelTypeTaskPlugin || providerChannelServes(ch, filter.RequestPath, modelName)
		}
		if ch.Type == constant.ChannelTypeTaskPlugin || ch.Type == constant.ChannelTypeNewAPI {
			// A New API channel serves every plugin it is extended with; the
			// pinned plugin or any shared-model candidate may execute there.
			setting := ch.GetSetting()
			return setting.BindsTaskPlugin(filter.TaskPluginKey) || slices.ContainsFunc(filter.TaskPluginKeys, setting.BindsTaskPlugin)
		}
		return slices.Contains(filter.TaskPluginChannelTypes, ch.Type)
	case dto.FilterTaskPluginEndpoint:
		pluginChannel := slices.Contains(filter.TaskPluginChannelTypes, ch.Type)
		if ch.Type == constant.ChannelTypeTaskPlugin || ch.Type == constant.ChannelTypeNewAPI {
			pluginChannel = slices.ContainsFunc(filter.TaskPluginKeys, ch.GetSetting().BindsTaskPlugin)
		}
		relayChannel := ch.Type != constant.ChannelTypeTaskPlugin || providerChannelServes(ch, filter.RequestPath, modelName)
		if filter.TaskPluginRelayOnly {
			return relayChannel && !pluginChannel
		}
		// Ordinary channels and matching plugin channels compete using the same
		// group, priority, weight, affinity, and pin rules. Unrelated type-61
		// plugins cannot execute this endpoint unless their relay routes do.
		return relayChannel || pluginChannel
	case dto.FilterResponsesWebSocket:
		if !ch.GetSetting().ResponsesWebSocketEnabled {
			return false
		}
		switch ch.Type {
		case constant.ChannelTypeOpenAI, constant.ChannelTypeAzure, constant.ChannelTypeCodex, constant.ChannelTypeSub2API, constant.ChannelTypeNewAPI:
			return true
		case constant.ChannelTypeAdvancedCustom:
			// The session forwards native Responses events without protocol
			// conversion, so only a converter-free /v1/responses route qualifies.
			route, ok := ch.GetOtherSettings().AdvancedCustom.MatchPathForModel("/v1/responses", modelName)
			return ok && route.IsNative()
		case constant.ChannelTypeTaskPlugin:
			// The same rule on the relay routes of the channel's plugin.
			plugin, ok := jsplugin.DefaultRegistry.Get(ch.GetSetting().TaskPluginKey)
			return ok && plugin.Meta.ServesResponsesWebSocket(modelName)
		default:
			return false
		}
	default:
		return true
	}
}

// providerChannelServes reports a task plugin channel whose plugin relays
// requestPath for modelName through its relay routes, as an Advanced Custom
// channel with those routes would.
func providerChannelServes(ch *Channel, requestPath, modelName string) bool {
	if ch.Type != constant.ChannelTypeTaskPlugin || requestPath == "" {
		return false
	}
	plugin, ok := jsplugin.DefaultRegistry.Get(ch.GetSetting().TaskPluginKey)
	if !ok || !plugin.Meta.HasProviderPart() {
		return false
	}
	_, ok = plugin.Meta.RelayRoute(requestPath, modelName)
	return ok
}

// ChannelSupportsResponsesWebSocket reports whether ch is enabled and can
// serve the Responses WebSocket protocol for at least one of its models.
func ChannelSupportsResponsesWebSocket(ch *Channel) bool {
	if ch == nil || ch.Status != common.ChannelStatusEnabled || !ch.GetSetting().ResponsesWebSocketEnabled {
		return false
	}
	models := ch.GetModels()
	if len(models) == 0 {
		ok, _ := ChannelSatisfiesFilters(ch, "", responsesWebSocketEligibilityFilters)
		return ok
	}
	for _, modelName := range models {
		if ok, _ := ChannelSatisfiesFilters(ch, modelName, responsesWebSocketEligibilityFilters); ok {
			return true
		}
	}
	return false
}

// HasResponsesWebSocketChannelInGroups reports whether any enabled channel
// serving at least one model in groups satisfies the Responses WebSocket
// filters. On transient cache or database errors it returns (true, err) so
// callers fail open instead of falsely rejecting WebSocket handshakes.
func HasResponsesWebSocketChannelInGroups(ctx context.Context, groups []string) (bool, error) {
	if len(groups) == 0 {
		return false, nil
	}
	if !common.MemoryCacheEnabled {
		if DB == nil {
			return true, errors.New("database is not initialized")
		}
		var abilities []Ability
		if err := DB.WithContext(ctx).
			Select("channel_id, model").
			Where(commonGroupCol+" IN ? AND enabled = ?", groups, true).
			Find(&abilities).Error; err != nil {
			return true, err
		}
		if len(abilities) == 0 {
			return false, nil
		}
		seenIDs := make(map[int]struct{}, len(abilities))
		ids := make([]int, 0, len(abilities))
		for _, a := range abilities {
			if _, exists := seenIDs[a.ChannelId]; exists {
				continue
			}
			seenIDs[a.ChannelId] = struct{}{}
			ids = append(ids, a.ChannelId)
		}
		var channels []*Channel
		if err := DB.WithContext(ctx).
			Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).
			Find(&channels).Error; err != nil {
			return true, err
		}
		byID := make(map[int]*Channel, len(channels))
		for _, ch := range channels {
			if ch != nil && ch.GetSetting().ResponsesWebSocketEnabled {
				byID[ch.Id] = ch
			}
		}
		if len(byID) == 0 {
			return false, nil
		}
		for _, a := range abilities {
			ch := byID[a.ChannelId]
			if ch == nil {
				continue
			}
			if ok, _ := ChannelSatisfiesFilters(ch, a.Model, responsesWebSocketEligibilityFilters); ok {
				return true, nil
			}
		}
		return false, nil
	}

	if channelCacheExpired() {
		return true, ErrChannelCacheStale
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	skipped := make(map[int]struct{})
	for _, group := range groups {
		for modelName, channelIDs := range group2model2channels[group] {
			for _, id := range channelIDs {
				if _, skip := skipped[id]; skip {
					continue
				}
				ch := channelsIDM[id]
				if ch == nil || ch.Status != common.ChannelStatusEnabled || !ch.GetSetting().ResponsesWebSocketEnabled {
					skipped[id] = struct{}{}
					continue
				}
				if ok, _ := ChannelSatisfiesFilters(ch, modelName, responsesWebSocketEligibilityFilters); ok {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
