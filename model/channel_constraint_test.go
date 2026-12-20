package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterCandidateIDs(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	betaSetting := `{"task_plugin_key":"beta"}`
	alpha := &Channel{Id: 900001, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &alphaSetting}
	beta := &Channel{Id: 900002, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &betaSetting}
	ordinary := &Channel{Id: 900003, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled}
	kling := &Channel{Id: 900004, Type: constant.ChannelTypeKling, Status: common.ChannelStatusEnabled}
	jimeng := &Channel{Id: 900005, Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled}
	matchingCustom := &Channel{Id: 900010, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	matchingCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})
	otherCustom := &Channel{Id: 900011, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	otherCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	pathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: "/v1/chat/completions"}
	emptyPathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: ""}

	tests := []struct {
		name      string
		ids       []int
		modelName string
		filters   []dto.ChannelFilter
		wantKept  []int
		wantEmpty dto.ChannelFilterKind
	}{
		{
			name:      "identity keeps matching type-59 key",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("alpha", nil),
			wantKept:  []int{900001},
		},
		{
			name:      "identity empty key drops all type-59",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity empty key keeps ordinary channel",
			ids:       []int{900003},
			modelName: "ordinary",
			filters:   identityFilters("", nil),
			wantKept:  []int{900003},
		},
		{
			name:      "identity keeps matching legacy type",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "identity keeps all listed legacy types",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling, constant.ChannelTypeJimeng}),
			wantKept:  []int{900004, 900005},
		},
		{
			name:      "identity keyed with no types drops legacy",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity drops missing cache entry",
			ids:       []int{900004, 999999},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "empty request path is a passthrough including missing ids",
			ids:       []int{900003, 900010, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{emptyPathFilter},
			wantKept:  []int{900003, 900010, 999999},
		},
		{
			name:      "request path keeps missing cache entry for consistency",
			ids:       []int{900003, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 999999},
		},
		{
			name:      "request path keeps matching type-58 and ordinary",
			ids:       []int{900003, 900010, 900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 900010},
		},
		{
			name:      "request path empties when only unmatched type-58 remains",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
		{
			name:      "intersection attributes empty set to identity after path keeps candidates",
			ids:       []int{900001, 900010},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter, identityFilters("missing", nil)[0]},
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "intersection attributes empty set to path when path runs first",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{identityFilters("", nil)[0], pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
	}

	channelSyncLock.Lock()
	previous := channelsIDM
	channelsIDM = map[int]*Channel{
		900001: alpha,
		900002: beta,
		900003: ordinary,
		900004: kling,
		900005: jimeng,
		900010: matchingCustom,
		900011: otherCustom,
	}
	t.Cleanup(func() {
		channelsIDM = previous
		channelSyncLock.Unlock()
	})

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			kept, emptiedBy := filterCandidateIDs(testCase.ids, testCase.modelName, testCase.filters)
			if testCase.wantKept == nil {
				assert.Nil(t, kept)
			} else {
				assert.Equal(t, testCase.wantKept, kept)
			}
			assert.Equal(t, testCase.wantEmpty, emptiedBy)
		})
	}
}

func TestChannelSatisfiesFilters(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	alpha := &Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Setting: &alphaSetting}
	ordinary := &Channel{Id: 2, Type: constant.ChannelTypeOpenAI}
	custom := &Channel{Id: 3, Type: constant.ChannelTypeAdvancedCustom}
	custom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	ok, kind := ChannelSatisfiesFilters(nil, "gpt-4", nil)
	assert.False(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("alpha", nil))
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("beta", nil))
	assert.False(t, ok)
	assert.Equal(t, dto.FilterTaskPluginIdentity, kind)

	ok, kind = ChannelSatisfiesFilters(ordinary, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/chat/completions",
	}})
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(custom, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/responses",
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterRequestPath, kind)
}

// A task plugin channel takes a Responses WebSocket session when the switch
// is on and its plugin's /v1/responses route for the model has no converter,
// the rule an Advanced Custom channel follows.
func TestTaskPluginChannelResponsesWebSocket(t *testing.T) {
	for key, relay := range map[string]string{
		"ws-native":    `[{incoming_path: "/v1/responses", upstream_path: "/responses", models: ["m1"]}]`,
		"ws-converted": `[{incoming_path: "/v1/responses", upstream_path: "/responses", converter: "plugin"}]`,
	} {
		source := `export const meta = {apiVersion: 1, key: "` + key + `", name: "WS", version: "1.0.0", author: {name: "Test"}, relay: ` + relay + `};`
		if key == "ws-converted" {
			source += `export function convertRequest(ctx, req) { return {body: req.body}; } export function convertResponse(ctx, res) { return {body: res.body}; } export function convertStreamEvent() { return {}; }`
		}
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(key) })
	}
	channel := func(key string, enabled bool) *Channel {
		ch := &Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin}
		ch.SetSetting(kitdto.ChannelSettings{TaskPluginKey: key, ResponsesWebSocketEnabled: enabled})
		return ch
	}
	filters := []dto.ChannelFilter{{Kind: dto.FilterResponsesWebSocket}}

	ok, _ := ChannelSatisfiesFilters(channel("ws-native", true), "m1", filters)
	assert.True(t, ok)
	ok, kind := ChannelSatisfiesFilters(channel("ws-native", false), "m1", filters)
	assert.False(t, ok, "the channel switch is off")
	assert.Equal(t, dto.FilterResponsesWebSocket, kind)
	ok, _ = ChannelSatisfiesFilters(channel("ws-native", true), "m2", filters)
	assert.False(t, ok, "the route does not serve the model")
	ok, _ = ChannelSatisfiesFilters(channel("ws-converted", true), "m1", filters)
	assert.False(t, ok, "a converted route cannot forward native events")
	ok, _ = ChannelSatisfiesFilters(channel("ws-missing", true), "m1", filters)
	assert.False(t, ok)
}

func TestChannelSupportsResponsesWebSocket(t *testing.T) {
	newChannel := func(chType, status int, wsEnabled bool, models string, other *kitdto.ChannelOtherSettings) *Channel {
		ch := &Channel{Id: 1, Type: chType, Status: status, Models: models}
		ch.SetSetting(kitdto.ChannelSettings{ResponsesWebSocketEnabled: wsEnabled})
		if other != nil {
			ch.SetOtherSettings(*other)
		}
		return ch
	}

	nativeCustom := &kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/upstream/responses",
				Models:       []string{"gpt-ws"},
			}},
		},
	}
	convertedCustom := &kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Models:       []string{"gpt-ws"},
				Converter:    "openai_responses_to_openai_chat_completions",
			}},
		},
	}

	cases := []struct {
		name string
		ch   *Channel
		want bool
	}{
		{name: "nil channel", ch: nil, want: false},
		{name: "openai enabled with ws", ch: newChannel(constant.ChannelTypeOpenAI, common.ChannelStatusEnabled, true, "gpt-ws", nil), want: true},
		{name: "newapi enabled with ws", ch: newChannel(constant.ChannelTypeNewAPI, common.ChannelStatusEnabled, true, "gpt-ws", nil), want: true},
		{name: "newapi enabled without ws", ch: newChannel(constant.ChannelTypeNewAPI, common.ChannelStatusEnabled, false, "gpt-ws", nil), want: false},
		{name: "newapi disabled with ws", ch: newChannel(constant.ChannelTypeNewAPI, common.ChannelStatusManuallyDisabled, true, "gpt-ws", nil), want: false},
		{name: "anthropic enabled with ws", ch: newChannel(constant.ChannelTypeAnthropic, common.ChannelStatusEnabled, true, "claude-4", nil), want: false},
		{name: "advanced custom native route", ch: newChannel(constant.ChannelTypeAdvancedCustom, common.ChannelStatusEnabled, true, "gpt-ws", nativeCustom), want: true},
		{name: "advanced custom non-matching model", ch: newChannel(constant.ChannelTypeAdvancedCustom, common.ChannelStatusEnabled, true, "other-model", nativeCustom), want: false},
		{name: "advanced custom converted route", ch: newChannel(constant.ChannelTypeAdvancedCustom, common.ChannelStatusEnabled, true, "gpt-ws", convertedCustom), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ChannelSupportsResponsesWebSocket(tc.ch))
		})
	}
}

func TestHasResponsesWebSocketChannelInGroupsMemoryCache(t *testing.T) {
	wsOff := &Channel{Id: 910001, Type: constant.ChannelTypeNewAPI, Status: common.ChannelStatusEnabled, Models: "gpt-ws"}
	wsOff.SetSetting(kitdto.ChannelSettings{ResponsesWebSocketEnabled: false})
	wsOn := &Channel{Id: 910002, Type: constant.ChannelTypeNewAPI, Status: common.ChannelStatusEnabled, Models: "gpt-ws"}
	wsOn.SetSetting(kitdto.ChannelSettings{ResponsesWebSocketEnabled: true})
	wsDisabled := &Channel{Id: 910003, Type: constant.ChannelTypeNewAPI, Status: common.ChannelStatusManuallyDisabled, Models: "gpt-ws"}
	wsDisabled.SetSetting(kitdto.ChannelSettings{ResponsesWebSocketEnabled: true})

	prevMemory := common.MemoryCacheEnabled
	prevLastRefresh := channelCacheLastRefresh.Load()
	channelSyncLock.Lock()
	prevChannels := channelsIDM
	prevGroupMap := group2model2channels
	channelsIDM = map[int]*Channel{
		wsOff.Id:      wsOff,
		wsOn.Id:       wsOn,
		wsDisabled.Id: wsDisabled,
	}
	group2model2channels = map[string]map[string][]int{
		"no-ws":       {"gpt-ws": {wsOff.Id, wsDisabled.Id}},
		"has-ws":      {"gpt-ws": {wsOff.Id, wsOn.Id}},
		"empty-group": {},
	}
	channelSyncLock.Unlock()
	common.MemoryCacheEnabled = true
	channelCacheLastRefresh.Store(0)
	t.Cleanup(func() {
		common.MemoryCacheEnabled = prevMemory
		channelCacheLastRefresh.Store(prevLastRefresh)
		channelSyncLock.Lock()
		channelsIDM = prevChannels
		group2model2channels = prevGroupMap
		channelSyncLock.Unlock()
	})

	ctx := context.Background()
	cases := []struct {
		name   string
		groups []string
		want   bool
	}{
		{name: "no groups", groups: nil, want: false},
		{name: "empty group", groups: []string{"empty-group"}, want: false},
		{name: "group with only ws-off and disabled channels", groups: []string{"no-ws"}, want: false},
		{name: "group with ws-enabled channel", groups: []string{"has-ws"}, want: true},
		{name: "multi-group with ws in second group", groups: []string{"no-ws", "has-ws"}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			supported, err := HasResponsesWebSocketChannelInGroups(ctx, tc.groups)
			require.NoError(t, err)
			assert.Equal(t, tc.want, supported)
		})
	}
}
