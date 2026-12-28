package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupAccountAtomicHTTPPostgres(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}, &model.UserGroupPricingAudit{}))
	require.NoError(t, db.Create(&model.User{Id: 11, Username: "account-qa", Group: "default", AffCode: "account-qa", Status: common.UserStatusEnabled, Role: common.RoleCommonUser}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "GroupRatio", Value: `{"default":1,"gpt-main":0.35,"private":1}`}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "GroupCatalogMetadata", Value: `{"private":{"exclusive":true,"label":"Private"}}`}).Error)
	require.NoError(t, db.Create(&model.UserGroupPricing{UserID: 11, Revision: 4, RatiosJSON: `{"gpt-main":0.3}`}).Error)
	put := func(body gin.H) int {
		c, w := newGroupRenameContext(t, http.MethodPut, "/api/option/groups/accounts/11", body, 1)
		c.Params = gin.Params{{Key: "user_id", Value: "11"}}
		PutGroupAccount(c)
		return w.Code
	}
	active := func(want int64) {
		t.Helper()
		var n int64
		require.NoError(t, db.Model(&model.UserGroupEntitlement{}).Where("user_id = ? AND group_name = ?", 11, "private").Count(&n).Error)
		assert.Equal(t, want, n)
	}
	payload := gin.H{"revision": 0, "groups": []string{"private"}, "pricing_revision": 3, "rates": []gin.H{{"group": "gpt-main", "ratio": nil}, {"group": "default", "ratio": "0"}}}
	// The grant would be written first without a single transaction.
	require.Equal(t, http.StatusConflict, put(payload))
	active(0)
	payload["pricing_revision"] = 4
	for _, bad := range []any{
		[]gin.H{{"group": "default", "ratio": "0.1"}, {"group": "missing", "ratio": "0.2"}},
		[]gin.H{{"group": "private", "ratio": "1"}, {"group": "private", "ratio": "2"}},
		[]gin.H{{"group": "private"}}, []gin.H{{"group": "private", "ratio": 0}},
		[]gin.H{{"group": "private", "ratio": "1e4"}},
	} {
		require.Equal(t, http.StatusBadRequest, put(gin.H{"revision": 0, "groups": []string{"private"}, "pricing_revision": 4, "rates": bad}))
		active(0)
	}
	require.Equal(t, http.StatusOK, put(payload))
	active(1)
	var pricing model.UserGroupPricing
	require.NoError(t, db.First(&pricing, 11).Error)
	assert.EqualValues(t, 5, pricing.Revision)
	assert.JSONEq(t, `{"default":0}`, pricing.RatiosJSON)
	var audits []model.UserGroupPricingAudit
	require.NoError(t, db.Where("user_id = ?", 11).Find(&audits).Error)
	require.Len(t, audits, 1)
	assert.JSONEq(t, `{"gpt-main":0.3}`, audits[0].PreviousRatiosJSON)
	assert.JSONEq(t, `{"default":0}`, audits[0].RatiosJSON)
	assert.Equal(t, 990001, audits[0].ActorID)
	// A stale catalog cannot silently restore a rate, even when price revision is fresh.
	require.Equal(t, http.StatusConflict, put(gin.H{"revision": 0, "pricing_revision": 5, "rates": []gin.H{{"group": "default", "ratio": "1"}}}))
	require.Equal(t, http.StatusOK, put(gin.H{"revision": 1, "pricing_revision": 5, "rates": []gin.H{{"group": "default", "ratio": "0.5"}}}))
	active(1)
	require.Equal(t, http.StatusOK, put(gin.H{"revision": 1, "groups": []string{}}))
	active(0)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 990001).Update("role", common.RoleAdminUser).Error)
	require.Equal(t, http.StatusForbidden, put(gin.H{"revision": 2, "groups": []string{"private"}}))
	active(0)
}

func TestGroupAccountRejectsIncompleteUpdate(t *testing.T) {
	t.Setenv(common.IM21RolloutModeEnv, "active")
	for _, body := range []gin.H{
		{"revision": 0}, {"groups": []string{}}, {"revision": 0, "groups": nil},
		{"revision": 0, "rates": []gin.H{{"group": "private", "ratio": "1"}}},
		{"revision": 0, "pricing_revision": 0, "rates": []gin.H{{"group": "private"}}},
		{"revision": 0, "groups": []string{}, "user_id": 2},
	} {
		c, w := newGroupRenameContext(t, http.MethodPut, "/api/option/groups/accounts/11", body, 1)
		c.Params = gin.Params{{Key: "user_id", Value: "11"}}
		PutGroupAccount(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	}
}
