package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeTokenGroupRoutes(t *testing.T) {
	routes, err := NormalizeTokenGroupRoutes(TokenGroupRoutes{
		{Group: " a ", Models: []string{" z ", "b"}},
		{Group: "b", All: true},
	}, 2)
	require.NoError(t, err)
	assert.Equal(t, TokenGroupRoutes{
		{Group: "a", Models: []string{"b", "z"}},
		{Group: "b", All: true, Models: []string{}},
	}, routes)

	for _, tc := range []struct {
		name    string
		routes  TokenGroupRoutes
		message string
	}{
		{"no group", nil, "Please select a group"},
		{"too many groups", TokenGroupRoutes{{Group: "a", All: true}, {Group: "b", All: true}, {Group: "c", All: true}}, "A key can use at most {{max}} groups"},
		{"same group twice", TokenGroupRoutes{{Group: "a", All: true}, {Group: " a", All: true}}, "Invalid parameters"},
		{"virtual auto", TokenGroupRoutes{{Group: "auto", All: true}}, "Invalid parameters"},
		{"blank model", TokenGroupRoutes{{Group: "a", Models: []string{" "}}}, "Invalid parameters"},
		{"oversized model", TokenGroupRoutes{{Group: "a", Models: []string{strings.Repeat("m", 256)}}}, "Invalid parameters"},
		{"restricted group without models", TokenGroupRoutes{{Group: "a"}}, "Select at least one model for group {{group}}"},
		{"one model at two prices", TokenGroupRoutes{{Group: "a", All: true, Models: []string{"m"}}, {Group: "b", Models: []string{"m "}}}, "Model {{model}} can only use one group in the same key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeTokenGroupRoutes(tc.routes, 2)
			var message *common.Message
			require.ErrorAs(t, err, &message)
			assert.Equal(t, tc.message, message.Key)
		})
	}
}

func TestTokenGroupRoutesNeverMoveAnAssignedModel(t *testing.T) {
	routes := TokenGroupRoutes{
		{Group: "first", All: true},
		{Group: "second", All: true, Models: []string{"shared"}},
		{Group: "third", Models: []string{"only"}},
	}
	served := map[string][]string{"first": {"shared", "plain", "only"}, "second": {"plain", "late"}}
	serves := func(group, name string) (bool, error) {
		return common.StringsContains(served[group], name), nil
	}
	for name, want := range map[string]string{
		"shared":  "second", // its group does not serve it now; no other price may answer
		"plain":   "first",
		"late":    "second",
		"only":    "third",
		"unknown": "",
	} {
		group, ok, err := routes.GroupFor(name, serves)
		require.NoError(t, err)
		assert.Equal(t, want, group, name)
		assert.Equal(t, want != "", ok, name)
	}
	assert.True(t, routes.Covers("third", "only"))
	assert.False(t, routes.Covers("third", "plain"))
	assert.False(t, routes.Covers("elsewhere", "plain"))

	abilities := []AbilityWithChannel{}
	for _, entry := range [][2]string{{"first", "shared"}, {"second", "shared"}, {"first", "plain"}, {"second", "plain"}, {"first", "only"}, {"third", "only"}, {"third", "plain"}} {
		abilities = append(abilities, AbilityWithChannel{Ability: Ability{Group: entry[0], Model: entry[1]}})
	}
	kept := map[string]string{}
	for _, ability := range routes.FilterAbilities(abilities) {
		kept[ability.Model] += ability.Group
	}
	assert.Equal(t, map[string]string{"shared": "second", "plain": "first", "only": "third"}, kept)
}

// A pre-routing gateway reads auto_groups into []string. Any successful
// decode (including an empty list) would let it choose a price on its own.
func assertLegacyGatewayCannotRoute(t *testing.T, token *Token) {
	t.Helper()
	require.Equal(t, "auto", token.Group)
	require.False(t, token.SmartRouting)
	require.NotEmpty(t, token.AutoGroups)
	var oldGroups []string
	require.Error(t, common.UnmarshalJsonStr(token.AutoGroups, &oldGroups))
}

func TestPerModelAssignmentCannotFallBackToOrderedAuto(t *testing.T) {
	token := &Token{Group: "auto"}
	groups := []string{"default", "vip"}
	require.NoError(t, token.SetAutoGroups(groups))
	var legacy []string
	require.NoError(t, common.UnmarshalJsonStr(token.AutoGroups, &legacy))
	require.Equal(t, groups, legacy)
	previous := token.AutoGroups

	routes := TokenGroupRoutes{{Group: "default", All: true}, {Group: "vip", Models: []string{"shared"}}}
	require.NoError(t, token.SetGroupRoutes(routes))
	assertLegacyGatewayCannotRoute(t, token)
	names, err := token.GetAutoGroups()
	require.NoError(t, err)
	assert.Equal(t, groups, names)
	actual, err := token.GetGroupRoutes()
	require.NoError(t, err)
	owner, found, err := actual.GroupFor("shared", func(string, string) (bool, error) { return true, nil })
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "vip", owner)

	broken := *token
	broken.AutoGroups = previous
	_, err = broken.GetGroupRoutes()
	assert.Error(t, err, "the legacy scope cannot be paired with per-model rules")
	broken = *token
	broken.RoutingStrategy = "auto"
	_, err = broken.GetAutoGroups()
	assert.Error(t, err, "losing the strategy must not turn a fixed assignment into Auto")
}

func TestTokenGroupRoutesSurviveCacheUpdateAndRejectDamage(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	owner := createAccessTokenTestUser(t, "group-routes-owner")
	routes := TokenGroupRoutes{{Group: "a", All: true, Models: []string{"shared"}}, {Group: "b", Models: []string{"only"}}}
	token := Token{UserId: owner.Id, Key: "synthetic-group-routes", Name: "routes", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, token.SetGroupRoutes(routes))
	require.NoError(t, token.ValidateRoutingSettings())
	require.NoError(t, token.Insert())
	require.NoError(t, cacheSetTokenForTest(token))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assertLegacyGatewayCannotRoute(t, cached)
	stored, err := cached.GetGroupRoutes()
	require.NoError(t, err)
	assert.Equal(t, routes, stored)

	routes[0].Models = []string{}
	routes[1].Models = []string{"only", "shared"}
	require.NoError(t, token.SetGroupRoutes(routes))
	require.NoError(t, token.Update())
	_, err = cacheGetTokenByKey(token.Key)
	require.Error(t, err, "a new assignment must revoke the cached one")
	reloaded, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	stored, err = reloaded.GetGroupRoutes()
	require.NoError(t, err)
	assert.Equal(t, routes, stored)

	for _, damaged := range []string{"", "[]", `[{"all":true}]`, "not-json",
		`[{"all":true},null]`, `[{"all":true},{}]`,
		`[{"models":["shared"]},{"models":["shared"]}]`,
	} {
		broken := *reloaded
		broken.GroupRoutes = damaged
		_, err := broken.GetGroupRoutes()
		assert.Error(t, err, damaged)
		assert.Error(t, broken.ValidateRoutingSettings(), damaged)
	}
	// A cache entry written by a node without this column must not read as a
	// complete key.
	broken := *reloaded
	broken.Key = "synthetic-group-routes-old-node"
	require.NoError(t, cacheSetTokenForTest(broken))
	_, err = cacheGetTokenByKey(broken.Key)
	require.NoError(t, err)
	broken.Key, broken.GroupRoutes = "synthetic-group-routes-old-node-2", ""
	require.NoError(t, cacheSetTokenForTest(broken))
	_, err = cacheGetTokenByKey(broken.Key)
	assert.Error(t, err)
}

func TestGroupRenameKeepsModelsWithTheirRenamedGroup(t *testing.T) {
	setupGroupRenameTest(t)
	seedGroupRenameOption(t, "GroupRatio", `{"default":1,"old":2,"keep":3}`)
	user := User{Username: "routes-rename", AffCode: "routes-rename", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "token-routes-rename", Name: "t", Status: common.TokenStatusEnabled}
	require.NoError(t, token.SetGroupRoutes(TokenGroupRoutes{{Group: "keep", All: true}, {Group: "old", Models: []string{"m"}}}))
	require.NoError(t, DB.Create(&token).Error)

	_, err := ApplyGroupRename(GroupRenameApplyRequest{Options: map[string]string{
		"GroupRatio": `{"default":1,"keep":3}`,
	}})
	require.ErrorIs(t, err, ErrGroupRenameReferencedGroup)

	_, err = RenameGroups([]GroupRenameMapping{{From: "old", To: "new"}})
	require.NoError(t, err)
	var stored Token
	require.NoError(t, DB.First(&stored, token.Id).Error)
	assertLegacyGatewayCannotRoute(t, &stored)
	routes, err := stored.GetGroupRoutes()
	require.NoError(t, err)
	assert.Equal(t, TokenGroupRoutes{{Group: "keep", All: true, Models: []string{}}, {Group: "new", Models: []string{"m"}}}, routes)
}
