package service

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupTokenGroupRoutesTest offers one model in every group, one model in the
// first and last, and makes "vip" exclusive to user 101.
func setupTokenGroupRoutesTest(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2,"private":3}`))
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.UserGroupEntitlement{}))
	policy := model.Option{Key: "GroupCatalogMetadata", Value: `{"vip":{"exclusive":true}}`}
	require.NoError(t, db.Create(&policy).Error)
	require.NoError(t, model.LoadOptionsFromDatabase())
	t.Cleanup(func() {
		require.NoError(t, db.Delete(&policy).Error)
		require.NoError(t, model.LoadOptionsFromDatabase())
	})
	require.NoError(t, db.Create(&model.UserGroupEntitlement{UserID: 101, GroupName: "vip"}).Error)
	createChannelSelectAutoGroupsChannel(t, db, 2401, "default", "shared")
	createChannelSelectAutoGroupsChannel(t, db, 2402, "vip", "shared")
	createChannelSelectAutoGroupsChannel(t, db, 2403, "default", "plain")
	createChannelSelectAutoGroupsChannel(t, db, 2404, "vip", "vip-only")
	model.InitChannelCache()
	return db
}

func tokenGroupRoutesContext(t *testing.T, userID int, routes model.TokenGroupRoutes) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set("id", userID)
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	groups, err := AuthorizedTokenRouteGroups(context.Background(), userID, "default", routes)
	require.NoError(t, err)
	common.SetContextKey(c, constant.ContextKeyTokenGroupRoutes, routes)
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, groups)
	common.SetContextKey(c, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
	return c
}

func TestTokenGroupRoutesAuthorizeGrantedExclusiveGroups(t *testing.T) {
	setupTokenGroupRoutesTest(t)
	routes := model.TokenGroupRoutes{{Group: "vip", All: true}, {Group: "private", All: true}, {Group: "default", All: true}}
	for userID, want := range map[int][]string{101: {"vip", "default"}, 102: {"default"}} {
		groups, err := AuthorizedTokenRouteGroups(context.Background(), userID, "default", routes)
		require.NoError(t, err)
		assert.Equal(t, want, groups, "user %d", userID)
	}

	refused, err := ValidateTokenGroupRoutesForSave(context.Background(), 101, "default", routes)
	require.ErrorIs(t, err, ErrTokenGroupForbidden)
	assert.Equal(t, "private", refused)
	refused, err = ValidateTokenGroupRoutesForSave(context.Background(), 102, "default", routes)
	require.ErrorIs(t, err, ErrTokenGroupForbidden)
	assert.Equal(t, "vip", refused)
	_, err = ValidateTokenGroupRoutesForSave(context.Background(), 101, "default", model.TokenGroupRoutes{routes[0], routes[2]})
	require.NoError(t, err)
}

func TestBindTokenGroupRouteFixesOneGroupPerRequest(t *testing.T) {
	setupTokenGroupRoutesTest(t)
	routes := model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", All: true, Models: []string{"shared"}}}
	for _, tc := range []struct {
		name, model, group string
		channel            int
	}{
		{"assigned model uses its group", "shared", "vip", 2402},
		{"other models use the first group that serves them", "plain", "default", 2403},
		{"a later group serves what the first lacks", "vip-only", "vip", 2404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tokenGroupRoutesContext(t, 101, routes)
			require.True(t, TokenGroupRouteBindingPending(c))
			group, err := BindTokenGroupRoute(c, tc.model)
			require.NoError(t, err)
			assert.Equal(t, tc.group, group)
			assert.False(t, TokenGroupRouteBindingPending(c))
			assert.Equal(t, tc.group, common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
			assert.Equal(t, tc.group, common.GetContextKeyString(c, constant.ContextKeyTokenGroup))
			assert.Equal(t, []string{tc.group}, GetRequestAutoGroups(c, "default"), "an Auto retry must not recover a second price")

			channel, selected, selectErr := SelectChannelForRequest(c, tc.model, &RetryParam{
				Ctx: c, ModelName: tc.model, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: common.GetPointer(0),
			})
			require.Nil(t, selectErr)
			require.NotNil(t, channel)
			assert.Equal(t, tc.channel, channel.Id)
			assert.Equal(t, tc.group, selected)

			again, err := BindTokenGroupRoute(c, "plain")
			require.NoError(t, err)
			assert.Equal(t, tc.group, again, "a rewritten model name must not change the price")
		})
	}
}

func TestBindTokenGroupRouteRefusesInsteadOfChangingPrice(t *testing.T) {
	db := setupTokenGroupRoutesTest(t)
	assigned := model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}

	// The grant was withdrawn: "default" also serves the model, at another price.
	c := tokenGroupRoutesContext(t, 102, assigned)
	group, err := BindTokenGroupRoute(c, "shared")
	require.ErrorIs(t, err, ErrTokenGroupForbidden)
	assert.Equal(t, "vip", group)
	assert.True(t, TokenGroupRouteBindingPending(c))

	// Every channel of the assigned group is down.
	require.NoError(t, db.Model(&model.Channel{}).Where("id IN ?", []int{2402, 2403}).Update("status", common.ChannelStatusAutoDisabled).Error)
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id IN ?", []int{2402, 2403}).Update("enabled", false).Error)
	model.InitChannelCache()
	c = tokenGroupRoutesContext(t, 101, assigned)
	group, err = BindTokenGroupRoute(c, "shared")
	require.NoError(t, err)
	assert.Equal(t, "vip", group)

	// An unassigned model that is only down keeps the group that offers it.
	c = tokenGroupRoutesContext(t, 101, model.TokenGroupRoutes{{Group: "vip", All: true}, {Group: "default", All: true}})
	_, err = BindTokenGroupRoute(c, "plain")
	require.ErrorIs(t, err, ErrTokenModelNotRouted)
	group, err = BindUnavailableTokenGroupRoute(c, "plain")
	require.NoError(t, err)
	assert.Equal(t, "default", group)

	// A key without a group for all models offers nothing else.
	c = tokenGroupRoutesContext(t, 101, model.TokenGroupRoutes{{Group: "vip", Models: []string{"shared"}}})
	_, err = BindTokenGroupRoute(c, "vip-only")
	require.ErrorIs(t, err, ErrTokenModelNotRouted)
	_, err = BindUnavailableTokenGroupRoute(c, "vip-only")
	require.ErrorIs(t, err, ErrTokenModelNotRouted)
}

func TestTokenGroupRoutesOriginTaskStaysInAGroupOfTheKey(t *testing.T) {
	setupTokenGroupRoutesTest(t)
	previous := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = previous })
	channel := &model.Channel{Id: 2402}
	for _, tc := range []struct {
		name, origin, want string
		routes             model.TokenGroupRoutes
	}{
		{"created in the assigned group", "vip", "vip", model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}},
		{"unknown origin uses the assigned group", "", "vip", model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}},
		{"a whole group keeps the follow-ups of its tasks", "vip", "vip", model.TokenGroupRoutes{{Group: "default", All: true, Models: []string{"shared"}}, {Group: "vip", All: true}}},
		{"group limited to other models", "vip", "", model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"vip-only"}}}},
		{"group no longer in the key", "vip", "", model.TokenGroupRoutes{{Group: "default", All: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tokenGroupRoutesContext(t, 101, tc.routes)
			group, err := authorizedOriginTaskGroup(c, channel, "shared", []*model.Task{{Group: tc.origin, ChannelId: channel.Id}})
			assert.Equal(t, tc.want, group)
			assert.Equal(t, tc.want == "", err != nil)
		})
	}
}

func TestPerModelOriginWithoutGroupCannotChooseAnotherPrice(t *testing.T) {
	db := setupTokenGroupRoutesTest(t)
	const channelID = 2402
	// One upstream sells the same model at both rates. A channel pin alone
	// cannot tell us which group should be charged for a historical task.
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", ChannelId: channelID, Model: "shared", Enabled: true,
	}).Error)
	model.InitChannelCache()
	routes := model.TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}
	for _, tc := range []struct {
		name   string
		user   int
		origin string
		want   string
	}{
		{"unrecorded origin follows assignment", 101, "", "vip"},
		{"legacy auto follows assignment", 101, "auto", "vip"},
		{"revoked assignment cannot fall through", 102, "", ""},
		{"recorded origin retains its price", 101, "default", "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tokenGroupRoutesContext(t, tc.user, routes)
			common.SetContextKey(c, constant.ContextKeyOriginTasks, []*model.Task{{Group: tc.origin, ChannelId: channelID}})
			GetChannelConstraints(c).AddPin(dto.ChannelPin{Source: dto.PinSourceOriginTask, ChannelId: channelID, Rank: dto.PinRankOriginTask, RetryMode: dto.PinRetrySameChannel})
			ch, group, failure := SelectChannelForRequest(c, "shared", &RetryParam{
				Ctx: c, ModelName: "shared", TokenGroup: "auto", Retry: common.GetPointer(0),
			})
			if tc.want == "" {
				require.Nil(t, ch)
				require.NotNil(t, failure)
				assert.Equal(t, 403, failure.StatusCode)
				return
			}
			require.Nil(t, failure)
			require.NotNil(t, ch)
			assert.Equal(t, tc.want, group)
			assert.Equal(t, tc.want, common.GetContextKeyString(c, constant.ContextKeyTokenGroup))
			assert.Equal(t, tc.want, common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
			assert.Equal(t, []string{tc.want}, GetRequestAutoGroups(c, "default"))
			assert.False(t, TokenGroupRouteBindingPending(c))
		})
	}
}
