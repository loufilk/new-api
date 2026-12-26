package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupSettingsRejectMissingAndNullRatesBeforeSaving(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}))
	require.NoError(t, db.Create(&model.Option{Key: "GroupRatio", Value: `{"default":1,"first":0.8,"second":1.2,"third":0.5}`}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "UserUsableGroups", Value: `{"default":"Default group","first":"first","second":"second","third":"third"}`}).Error)
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"missing", map[string]any{"name": "first", "access": "everyone"}},
		{"null", map[string]any{"name": "second", "access": "everyone", "ratio": nil}},
		{"batch", map[string]any{"rates": map[string]any{"first": 0.25, "third": nil}}},
	} {
		snap, err := model.ReadGroupSettings(t.Context())
		require.NoError(t, err)
		tc.body["revision"] = snap.Revision
		path := "/api/option/groups"
		if tc.name == "batch" {
			path += "/rates"
		}
		c, w := newGroupRenameContext(t, "PUT", path, tc.body, 1)
		if tc.name == "batch" {
			PutGroupRates(c)
		} else {
			PutGroupSettings(c)
		}
		var got model.Option
		require.NoError(t, db.Where(&model.Option{Key: "GroupRatio"}).First(&got).Error)
		assert.Equal(t, 400, w.Code, tc.name)
		assert.JSONEq(t, `{"default":1,"first":0.8,"second":1.2,"third":0.5}`, got.Value)
		after, err := model.ReadGroupSettings(t.Context())
		require.NoError(t, err)
		assert.Equal(t, snap.Revision, after.Revision)
	}
	c, w := newGroupRenameContext(t, "PUT", "/api/option/groups", map[string]any{"name": "first", "access": "everyone", "ratio": 0, "revision": 0}, 1)
	PutGroupSettings(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	var got model.Option
	require.NoError(t, db.Where(&model.Option{Key: "GroupRatio"}).First(&got).Error)
	assert.JSONEq(t, `{"default":1,"first":0,"second":1.2,"third":0.5}`, got.Value)
}

func TestAssignedGroupReportsEffectiveVisibilityExceptions(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}))

	for key, value := range map[string]string{
		"GroupConfigVersion": "100",
		"GroupRatio":         `{"default":1,"special":2,"enterprise":1}`,
		"UserUsableGroups":   `{"default":"Default","special":"Special"}`,
		"group_ratio_setting.group_special_usable_group": `{"enterprise":{"+:special":"Special"},"default":{"-:special":"remove"},"legacy":{"special":"Special"}}`,
	} {
		require.NoError(t, db.Create(&model.Option{Key: key, Value: value}).Error)
	}
	c, w := newGroupRenameContext(t, "PUT", "/api/option/groups", map[string]any{"revision": 100, "name": "special", "ratio": 2, "access": "assigned"}, 1)
	PutGroupSettings(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	snap, err := model.ReadGroupSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"enterprise", "legacy"}, snap.VisibilityGrants["special"])
	assert.True(t, service.IsUserSelectableGroup("enterprise", "special"))
	assert.True(t, service.IsUserSelectableGroup("legacy", "special"))
	assert.False(t, service.IsUserSelectableGroup("default", "special"))
}
