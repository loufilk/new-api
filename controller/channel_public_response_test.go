package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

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

func TestHeaderPassthroughProjectionAndPatch(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"", false}, {`{}`, false}, {`{"re:^X-.*":true}`, false},
		{`{"*":false}`, true}, {`{" * ":"", "X-Private":"hidden"}`, true},
		{`{"*":`, false},
	} {
		ch := model.Channel{HeaderOverride: &tc.raw}
		result := publicChannel(&ch)
		assert.Equal(t, tc.want, result.HeaderPassthroughEnabled)
		assert.Nil(t, result.HeaderOverride)
		patch := PatchChannel{HeaderPassthroughEnabled: new(!tc.want)}
		assert.True(t, channelHasSensitiveChanges(&patch, &ch, map[string]any{"header_passthrough_enabled": !tc.want}))
	}
	raw, err := patchHeaderPassthrough(nil, true)
	require.NoError(t, err)
	require.NotNil(t, raw)
	assert.JSONEq(t, `{"*":true}`, *raw)
	raw, err = patchHeaderPassthrough(raw, false)
	require.NoError(t, err)
	require.NotNil(t, raw)
	assert.JSONEq(t, `{}`, *raw)
	_, err = patchHeaderPassthrough(new(`{"X-Private":"hidden"`), true)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hidden")
}

func TestHeaderPassthroughPostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, isolatedDSN := newAuditTestDatabase(t, "postgres", dsn)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}, &model.SystemSyncTopic{}))
	t.Setenv("TEST_CHANNEL_SQL_DSN", isolatedDSN)
	rootID := setupChannelCreateTest(t)
	ch := model.Channel{Name: "Header test", Type: 1, Models: "test-model", Group: "default", Key: "fixture-key", Status: common.ChannelStatusEnabled,
		HeaderOverride: new(`{" * ":true,"*":true,"X-Private":"fixture-secret","re:^X-Trace":true}`)}
	require.NoError(t, ch.Insert())
	check := func(body string, want bool) {
		t.Helper()
		var reply struct {
			Success bool
			Data    struct {
				Enabled *bool `json:"header_passthrough_enabled"`
			}
		}
		require.NoError(t, common.UnmarshalJsonStr(body, &reply))
		require.True(t, reply.Success, body)
		require.NotNil(t, reply.Data.Enabled)
		assert.Equal(t, want, *reply.Data.Enabled)
		assert.Contains(t, body, `"header_override":null`)
		assert.NotContains(t, body, "fixture-secret")
		assert.NotContains(t, body, "X-Private")
	}
	read := func(want bool) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/"+strconv.Itoa(ch.Id), nil)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(ch.Id)}}
		GetChannel(c)
		check(w.Body.String(), want)
	}
	read(true)
	version := publicChannel(&ch).Version
	edit := func(name string) *httptest.ResponseRecorder {
		return putUpdateChannel(t, rootID, common.RoleRootUser, fmt.Sprintf(`{"id":%d,"type":1,"name":%q,"models":"test-model","group":"default","expected_version":%d}`, ch.Id, name, version))
	}
	check(edit("First writer").Body.String(), true)
	stale := edit("Stale writer")
	require.Equal(t, http.StatusConflict, stale.Code, stale.Body.String())
	saved, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	require.Equal(t, "First writer", saved.Name)
	require.Equal(t, version+1, saved.EditVersion)
	require.Equal(t, "fixture-key", saved.Key)
	for _, tc := range []struct {
		fields string
		want   bool
	}{
		{`"header_override":"","remark":"unrelated"`, true},
		{`"header_passthrough_enabled":false`, false},
		{`"header_passthrough_enabled":true`, true},
	} {
		body := fmt.Sprintf(`{"id":%d,"type":1,"name":"Header test","models":"test-model","group":"default",%s}`, ch.Id, tc.fields)
		response := putUpdateChannel(t, rootID, common.RoleRootUser, body)
		check(response.Body.String(), tc.want)
		read(tc.want)
		stored, err := model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		rules := stored.GetHeaderOverride()
		assert.Equal(t, "fixture-secret", rules["X-Private"])
		assert.Equal(t, true, rules["re:^X-Trace"])
		if !tc.want {
			assert.Len(t, rules, 2)
		}
	}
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
