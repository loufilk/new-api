package controller

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func groupRoutesRequest(name string, routes ...map[string]any) map[string]any {
	body := baseTokenRequest(name)
	delete(body, "group")
	body["group_routes"] = routes
	return body
}

func storedGroupRoutes(t *testing.T, id int) (model.Token, model.TokenGroupRoutes) {
	t.Helper()
	var token model.Token
	require.NoError(t, model.DB.First(&token, id).Error)
	routes, err := token.GetGroupRoutes()
	require.NoError(t, err)
	return token, routes
}

func TestCreateKeyWithSeveralGroups(t *testing.T) {
	configureTokenAutoGroupsTest(t, "2", `[]`)
	user := setupTokenAutoGroupsControllerTest(t)
	whole := map[string]any{"group": "default", "all": true}
	picked := map[string]any{"group": "vip", "all": false, "models": []string{"shared"}}

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"same model in two groups", groupRoutesRequest("bad", map[string]any{"group": "default", "all": true, "models": []string{"shared"}}, picked)},
		{"group the account cannot use", groupRoutesRequest("bad", whole, map[string]any{"group": "private", "all": true})},
		{"restricted group without models", groupRoutesRequest("bad", whole, map[string]any{"group": "vip"})},
		{"more groups than allowed", groupRoutesRequest("bad", whole, picked, map[string]any{"group": "third", "all": true})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", tc.body, user.Id)
			AddToken(ctx)
			assert.False(t, decodeAPIResponse(t, rec).Success)
		})
	}
	both := groupRoutesRequest("bad", whole, picked)
	both["group"] = "default"
	ctx, rec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", both, user.Id)
	AddToken(ctx)
	assert.False(t, decodeAPIResponse(t, rec).Success, "one group and several groups contradict each other")
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Count(&count).Error)
	require.Zero(t, count)

	create := groupRoutesRequest("good", whole, picked)
	create["routing_strategy"] = "per_model"
	ctx, rec = newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", create, user.Id)
	AddToken(ctx)
	require.True(t, decodeAPIResponse(t, rec).Success, rec.Body.String())
	var created model.Token
	require.NoError(t, model.DB.First(&created).Error)
	_, routes := storedGroupRoutes(t, created.Id)
	assert.Equal(t, model.TokenGroupRoutes{
		{Group: "default", All: true, Models: []string{}},
		{Group: "vip", Models: []string{"shared"}},
	}, routes)
}

func TestEditKeyWithSeveralGroups(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `[]`)
	user := setupTokenAutoGroupsControllerTest(t)
	key := seedToken(t, model.DB, user.Id, "original", "synthetic-group-routes-edit")
	update := func(body map[string]any) tokenAPIResponse {
		current, _ := storedGroupRoutes(t, key.Id)
		body["id"], body["expected_version"] = key.Id, current.CacheRevision
		ctx, rec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", body, user.Id)
		UpdateToken(ctx)
		return decodeAPIResponse(t, rec)
	}
	want := model.TokenGroupRoutes{
		{Group: "vip", Models: []string{"shared"}},
		{Group: "default", All: true, Models: []string{}},
	}
	assert.False(t, update(map[string]any{"routing_strategy": "per_model"}).Success)
	assert.False(t, update(map[string]any{"group_routes": []any{}}).Success)
	assert.False(t, update(map[string]any{"routing_strategy": "price", "group_routes": want}).Success)
	require.True(t, update(map[string]any{"routing_strategy": "per_model", "group_routes": want}).Success)
	token, routes := storedGroupRoutes(t, key.Id)
	assert.Equal(t, want, routes)
	assert.Equal(t, model.TokenRoutingPerModel, token.RoutingStrategy)

	require.True(t, update(map[string]any{"name": "renamed", "no_retry_within_group": true}).Success)
	token, routes = storedGroupRoutes(t, key.Id)
	assert.Equal(t, "renamed", token.Name)
	assert.Equal(t, want, routes, "an edit that omits the groups keeps them")

	var response struct {
		GroupRoutes model.TokenGroupRoutes `json:"group_routes"`
		AutoGroups  []string               `json:"auto_groups"`
	}
	data, err := common.Marshal(buildMaskedTokenResponse(&token))
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(data, &response))
	assert.Equal(t, want, response.GroupRoutes)
	assert.Equal(t, []string{"vip", "default"}, response.AutoGroups)

	assert.False(t, update(map[string]any{"group_routes": []map[string]any{{"group": "private", "all": true}}}).Success)
	require.True(t, update(map[string]any{"group": "vip"}).Success)
	token, routes = storedGroupRoutes(t, key.Id)
	assert.Nil(t, routes)
	assert.Equal(t, "vip", token.Group)
	assert.Empty(t, token.GroupRoutes)
	assert.Empty(t, token.AutoGroups)
}

func TestKeyWithSeveralGroupsListsOnlyModelsItCanReach(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `[]`)
	user := setupTokenAutoGroupsControllerTest(t)
	previous := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"shared":1,"default-only":1,"vip-only":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previous)) })
	for group, models := range map[string][]string{"default": {"shared", "default-only"}, "vip": {"shared", "vip-only"}} {
		channel := model.Channel{Name: group, Type: constant.ChannelTypeOpenAI, Key: "synthetic", Status: common.ChannelStatusEnabled, Group: model.ChannelGroupList(group)}
		require.NoError(t, model.DB.Create(&channel).Error)
		for _, name := range models {
			require.NoError(t, model.DB.Create(&model.Ability{Group: group, Model: name, ChannelId: channel.Id, Enabled: true}).Error)
		}
	}
	token := &model.Token{UserId: user.Id}
	require.NoError(t, token.SetGroupRoutes(model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}))
	ctx, _ := newTokenAutoGroupsAuthenticatedContext(t, http.MethodGet, "/", nil, user.Id)
	channels := map[string]string{}
	models, err := getRoutableModelsForToken(ctx, &model.UserBase{Id: user.Id, Group: "default"}, token, func(channel *model.Channel, name string) bool {
		channels[name] += channel.Name
		return true
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"default-only", "shared"}, models)
	assert.Equal(t, map[string]string{"default-only": "default", "shared": "vip"}, channels)
}

// The assigned group can cost more or less than the first group. Neither a
// cheaper group nor a more expensive one may override the key owner's choice.
func TestKeyWithSeveralGroupsBillsTheAssignedGroup(t *testing.T) {
	t.Run("higher assigned rate", func(t *testing.T) {
		checkAssignedGroupCharge(t, `{"default":1,"vip":2}`, 2000)
	})
	t.Run("lower assigned rate", func(t *testing.T) {
		checkAssignedGroupCharge(t, `{"default":2,"vip":1}`, 1000)
	})
}

func checkAssignedGroupCharge(t *testing.T, ratios string, wantQuota int) {
	t.Helper()
	usage := `"usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}`
	fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); err == nil {
			_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_ws","status":"completed","model":"ws-billing","output":[],`+usage+`}}`))
			_, _, _ = ws.ReadMessage()
		}
	})
	fixture.httpUpstream = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_http","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],` + usage + `}`))
	}
	usable := setting.UserUsableGroups2JSONString()
	t.Cleanup(func() { require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usable)) })
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_ratio_setting.group_ratio": ratios}))
	vip := *fixture.channel
	vip.Id, vip.Name, vip.Group = 0, "group-routes-vip", model.ChannelGroupList("vip")
	require.NoError(t, model.DB.Create(&vip).Error)
	require.NoError(t, model.DB.Create(&model.Ability{ChannelId: vip.Id, Model: "ws-billing", Group: "vip", Enabled: true}).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("channel_id = ?", vip.Id).Delete(&model.Ability{}).Error)
		require.NoError(t, model.DB.Delete(&vip).Error)
	})
	key, err := model.GetTokenById(fixture.token.Id)
	require.NoError(t, err)
	key.RemainQuota = 10000
	require.NoError(t, key.SetGroupRoutes(model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"ws-billing"}}}))
	require.NoError(t, key.Update())
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
	setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = 0, 1000
	setting.ModelRequestRateLimitMutex.Lock()
	setting.ModelRequestRateLimitGroup = map[string][2]int{"vip": {2, 1000}}
	setting.ModelRequestRateLimitMutex.Unlock()

	request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hello"}`))
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusOK, response.StatusCode, "%s", body)
	select {
	case <-fixture.httpDone:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP request did not finish")
	}

	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hello"}`)))
	require.NoError(t, fixture.client.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, data, err := fixture.client.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(data), "response.completed")
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"again"}`)))
	_, data, err = fixture.client.ReadMessage()
	require.NoError(t, err)
	assert.Contains(t, string(data), `"status":429`, "both transports share the limit of the assigned group")
	fixture.closeAndWait(t)

	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	for _, entry := range logs {
		assert.Equal(t, "vip", entry.Group)
		assert.Equal(t, vip.Id, entry.ChannelId)
		assert.Equal(t, wantQuota, entry.Quota)
	}
	saved, err := model.GetTokenById(key.Id)
	require.NoError(t, err)
	assert.Equal(t, 10000-2*wantQuota, saved.RemainQuota)
	assert.Equal(t, 2*wantQuota, saved.UsedQuota)
	var owner model.User
	require.NoError(t, model.DB.First(&owner, key.UserId).Error)
	assert.Equal(t, 100000-2*wantQuota, owner.Quota)
	assert.Equal(t, 2*wantQuota, owner.UsedQuota)
}
