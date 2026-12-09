package controller

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicChannelResponseKeepsOperationalMetadataWithoutSecrets(t *testing.T) {
	origin := model.Channel{
		Id: 42, Name: "Search cluster", Models: "search-model", Group: "staging", Status: 3,
		Key:            "synthetic-provider-value",
		BaseURL:        new("https://upstream.invalid/api?profile=synthetic-endpoint-value"),
		HeaderOverride: new(`{"X-Operator":"synthetic-header-value"}`),
		ParamOverride:  new(`{"model_context":"synthetic-param-value"}`),
		Setting:        new(`{"Proxy":"http://operator:synthetic-proxy-value@proxy.invalid:8080","force_format":true,"task_plugin_key":"fixture"}`),
		OtherSettings:  `{"tool_loss_policy":"strict","advanced_custom":{"advanced_routes":[{"auth":{"value":"synthetic-route-value"}}]},"Plugin_Config":{"opaque":"synthetic-plugin-value"}}`,
		OtherInfo:      `{"status_reason":"synthetic-diagnostic-value","status_time":1700000000,"source":"ionet","deployment_id":"deployment-42","balance_detail":{"amount":10,"currency":"USD","error":"synthetic-balance-value","keys":{"0":{"amount":2,"error":"synthetic-key-balance-value"}}},"unrelated":"synthetic-info-value"}`,
		ChannelInfo: model.ChannelInfo{
			IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{0: 3},
			MultiKeyDisabledReason: map[int]string{0: "synthetic-disabled-value"},
			MultiKeyDisabledTime:   map[int]int64{0: 1700000000},
		},
	}
	reply := publicChannel(&origin)
	assert.Equal(t, 42, reply.Id)
	assert.Equal(t, "Search cluster", reply.Name)
	assert.Equal(t, "search-model", reply.Models)
	assert.Equal(t, "staging", reply.Group)
	assert.Equal(t, map[int]int{0: 3}, reply.ChannelInfo.MultiKeyStatusList)
	assert.Nil(t, reply.ChannelInfo.MultiKeyDisabledReason)
	assert.Nil(t, reply.BaseURL)
	require.NotNil(t, reply.Setting)
	assert.JSONEq(t, `{"force_format":true,"task_plugin_key":"fixture"}`, *reply.Setting)
	assert.JSONEq(t, `{"tool_loss_policy":"strict"}`, reply.OtherSettings)
	assert.JSONEq(t, `{"status_reason":"Upstream unavailable","status_time":1700000000,"source":"ionet","deployment_id":"deployment-42"}`, reply.OtherInfo)
	require.NotNil(t, reply.BalanceDetail)
	require.NotNil(t, reply.BalanceDetail.Amount)
	assert.Equal(t, float64(10), *reply.BalanceDetail.Amount)
	assert.Equal(t, "Balance check failed", reply.BalanceDetail.Error)
	assert.Equal(t, "Balance check failed", reply.BalanceDetail.Keys["0"].Error)
	encoded, err := common.Marshal(reply)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "synthetic-")
	assert.Contains(t, string(encoded), `"key":""`)
	assert.Contains(t, string(encoded), `"param_override":null`)
	assert.Contains(t, string(encoded), `"header_override":null`)
	assert.Equal(t, "synthetic-provider-value", origin.Key)
	assert.NotEmpty(t, origin.ChannelInfo.MultiKeyDisabledReason)
}

func TestPublicChannelReadKeepsOrdinaryRoutingConfiguration(t *testing.T) {
	origin := model.Channel{
		BaseURL:       new("https://upstream.invalid/api"),
		Setting:       new(`{"proxy":"http://proxy.invalid:8080","http_protocol":"http1"}`),
		OtherSettings: `{"advanced_custom":{"advanced_routes":[{"incoming_path":"/v1/models","upstream_path":"/api/models","auth":{"value":"{api_key}"}}]},"vertex_project_id":"fixture"}`,
	}
	reply := publicChannel(&origin)
	assert.Equal(t, origin.BaseURL, reply.BaseURL)
	assert.JSONEq(t, *origin.Setting, *reply.Setting)
	assert.JSONEq(t, origin.OtherSettings, reply.OtherSettings)
}

func TestPublicChannelRoundTripRetainsWithheldFields(t *testing.T) {
	origin := model.Channel{
		BaseURL:        new("https://upstream.invalid/api?profile=synthetic-endpoint-value"),
		ParamOverride:  new(`{"model_context":"held"}`),
		HeaderOverride: new(`{"X-Operator":"held"}`),
		Setting:        new(`{"proxy":"http://operator:fixture@proxy.invalid:8080","force_format":true}`),
		OtherSettings:  `{"plugin_config":{"opaque":"fixture"},"advanced_custom":{"advanced_routes":[{"upstream_path":"/api/models?profile=fixture"}]},"tool_loss_policy":"safe"}`,
	}
	patch := PatchChannel{Channel: model.Channel{
		Name: "Updated name", BaseURL: new(""), ParamOverride: new(""), HeaderOverride: new(""),
		Setting:       new(`{"proxy":"","force_format":false}`),
		OtherSettings: `{"tool_loss_policy":"strict"}`,
		OtherInfo:     `{"status_time":1700000000}`,
	}}
	fields := map[string]any{"name": "Updated name", "base_url": "", "param_override": "", "header_override": "", "setting": *patch.Setting, "settings": patch.OtherSettings, "other_info": patch.OtherInfo}
	preserved := preserveChannelReadOnlySecrets(&patch, &origin, fields)
	assert.Equal(t, "Updated name", patch.Name)
	assert.Equal(t, origin.BaseURL, patch.BaseURL)
	assert.Nil(t, patch.ParamOverride)
	assert.Nil(t, patch.HeaderOverride)
	assert.NotContains(t, fields, "param_override")
	assert.NotContains(t, fields, "header_override")
	assert.NotContains(t, fields, "other_info")
	assert.Empty(t, patch.OtherInfo)
	assert.JSONEq(t, `{"proxy":"http://operator:fixture@proxy.invalid:8080","force_format":false}`, *patch.Setting)
	assert.JSONEq(t, `{"plugin_config":{"opaque":"fixture"},"advanced_custom":{"advanced_routes":[{"upstream_path":"/api/models?profile=fixture"}]},"tool_loss_policy":"strict"}`, patch.OtherSettings)
	assert.False(t, preserved.conflicts(&origin, &origin))
	locked := origin
	locked.Setting = new(`{"proxy":"http://new-operator:fixture@proxy.invalid:8080"}`)
	assert.True(t, preserved.conflicts(&origin, &locked))

	patch.ParamOverride = new("{}")
	patch.HeaderOverride = new("{}")
	patch.Setting = new(`{"proxy":null}`)
	patch.OtherSettings = `{"plugin_config":null,"advanced_custom":null}`
	fields["param_override"], fields["header_override"] = "{}", "{}"
	preserveChannelReadOnlySecrets(&patch, &origin, fields)
	assert.Equal(t, "{}", *patch.ParamOverride)
	assert.Equal(t, "{}", *patch.HeaderOverride)
	assert.JSONEq(t, `{"proxy":null}`, *patch.Setting)
	assert.JSONEq(t, `{"plugin_config":null,"advanced_custom":null}`, patch.OtherSettings)
}

func TestPublicChannelKeyStatusOnlyExposesOperationalFields(t *testing.T) {
	info := model.ChannelInfo{
		MultiKeyStatusList:     map[int]int{1: common.ChannelStatusAutoDisabled, 2: common.ChannelStatusManuallyDisabled},
		MultiKeyDisabledReason: map[int]string{1: "fixture diagnostic details", 2: model.ChannelStatusReasonPluginNeedsLogin},
		MultiKeyDisabledTime:   map[int]int64{1: 1700000000, 2: 1700000001},
	}
	active := publicChannelKeyStatus(0, info)
	assert.Equal(t, KeyStatus{Index: 0, Status: common.ChannelStatusEnabled}, active)
	disabled := publicChannelKeyStatus(1, info)
	assert.Equal(t, KeyStatus{Index: 1, Status: common.ChannelStatusAutoDisabled, DisabledTime: 1700000000, Reason: "Upstream unavailable"}, disabled)
	login := publicChannelKeyStatus(2, info)
	assert.Equal(t, model.ChannelStatusReasonPluginNeedsLogin, login.Reason)
	wire, err := common.Marshal(disabled)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"key_preview":""`)
}

func TestChannelKeyStatusPage(t *testing.T) {
	ch := model.Channel{Key: "a\nb\nc\nd\ne", ChannelInfo: model.ChannelInfo{
		MultiKeyStatusList:     map[int]int{-1: 2, 0: 3, 2: 1, 3: 2, 4: 9, 99: 3},
		MultiKeyDisabledReason: map[int]string{0: "private upstream detail"},
	}}
	for _, filter := range []*int{nil, new(1), new(2), new(3), new(9), new(12)} {
		var expected []KeyStatus
		for i := range ch.GetKeys() {
			k := publicChannelKeyStatus(i, ch.ChannelInfo)
			if filter == nil || k.Status == *filter {
				expected = append(expected, k)
			}
		}
		for _, size := range []int{1, 2, 50, math.MaxInt} {
			for _, requested := range []int{-1, 1, 2, 99, math.MaxInt} {
				out := channelKeyStatusPage(&ch, MultiKeyManageRequest{Page: requested, PageSize: size, Status: filter})
				pages := 1
				if len(expected) > 0 {
					pages = 1 + (len(expected)-1)/size
				}
				page := min(max(1, requested), pages)
				assert.Equal(t, page, out.Page)
				assert.Equal(t, pages, out.TotalPages)
				assert.Equal(t, len(expected), out.Total)
				assert.Equal(t, size, out.PageSize)
				assert.Equal(t, 2, out.EnabledCount)
				assert.Equal(t, 1, out.ManualDisabledCount)
				assert.Equal(t, 1, out.AutoDisabledCount)
				start := (page - 1) * size
				assert.Equal(t, expected[start:start+min(size, len(expected)-start)], out.Keys)
			}
		}
	}
	for _, key := range []string{"", "\n", "\n \na\n", " [1,2] ", "[broken\nb", "[]", "   "} {
		ch.Key = key
		assert.Equal(t, len(ch.GetKeys()), ch.KeyCount())
	}
	ch.Keys = []string{"a", "b"}
	ch.Key = "db snapshot"
	assert.Equal(t, len(ch.GetKeys()), ch.KeyCount())
	out := channelKeyStatusPage(&model.Channel{}, MultiKeyManageRequest{})
	assert.Nil(t, out.Keys)
	assert.Equal(t, 1, out.Page)
	assert.Equal(t, 1, out.TotalPages)
	assert.Equal(t, 50, out.PageSize)
}

func TestRemoveManagedKeys(t *testing.T) {
	for _, index := range []*int{nil, new(1)} {
		ch := model.Channel{Key: "live\nremove\nmanual", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 3,
			MultiKeyStatusList: map[int]int{1: 3, 2: 2}, MultiKeyDisabledTime: map[int]int64{0: 42, 1: 43, 2: 44}, MultiKeyDisabledReason: map[int]string{0: "old", 1: "unavailable", 2: "manual"},
		}}
		n, err := removeManagedKeys(&ch, index)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Equal(t, 2, ch.ChannelInfo.MultiKeySize)
		assert.Equal(t, []string{"live", "manual"}, ch.GetKeys())
		assert.Equal(t, map[int]int{1: 2}, ch.ChannelInfo.MultiKeyStatusList)
		assert.EqualValues(t, 44, ch.ChannelInfo.MultiKeyDisabledTime[1])
		assert.Equal(t, "manual", ch.ChannelInfo.MultiKeyDisabledReason[1])
		_, retained := ch.ChannelInfo.MultiKeyDisabledTime[0]
		assert.Equal(t, index != nil, retained)
	}
	nested := model.Channel{Key: "[[1,2],3]"}
	_, err := removeManagedKeys(&nested, new(1))
	require.NoError(t, err)
	assert.Equal(t, []string{"[1,2]"}, nested.GetKeys())
	ch := model.Channel{Key: "[{\n  \"id\": 1\n},{}]", ChannelInfo: model.ChannelInfo{MultiKeySize: 5}}
	_, err = removeManagedKeys(&ch, new(4))
	require.Error(t, err)
	want := ch.GetKeys()[0]
	_, err = removeManagedKeys(&ch, new(1))
	require.NoError(t, err)
	require.Equal(t, []string{want}, ch.GetKeys())
	_, err = removeManagedKeys(&ch, new(0))
	require.Error(t, err)
	_, err = removeManagedKeys(&ch, nil)
	require.Error(t, err)
	ch.ChannelInfo.MultiKeyStatusList = map[int]int{0: common.ChannelStatusAutoDisabled}
	n, err := removeManagedKeys(&ch, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Empty(t, ch.GetKeys())
}
