package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminOpenWorkPostgres(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.SupportTicket{}, &model.QuotaData{}, &model.TopUp{}, &model.PartnerApplication{}, &model.CustomerInvoiceApplication{}, &model.CasbinRule{}))
	for _, ticket := range []model.SupportTicket{
		{Subject: "Edited title", Category: "withdrawal", Status: "processing", UserID: 45},
		{Subject: "#withdrawal", Category: "billing", Status: "processing", UserID: 46, AdminUnread: true},
		{Subject: "Done", Category: "withdrawal_recorded", Status: "processing", UserID: 47},
		{Subject: "Closed", Category: "withdrawal", Status: "resolved", UserID: 48},
	} {
		require.NoError(t, db.Create(&ticket).Error)
	}
	for i, status := range []string{"submitted", "reviewing", "approved"} {
		require.NoError(t, db.Create(&model.PartnerApplication{UserID: 101 + i, RequestKey: status, Status: status, SiteName: "confidential-site", QuotesJSON: "[]"}).Error)
	}
	for i, status := range []string{"pending", "issued"} {
		require.NoError(t, db.Create(&model.CustomerInvoiceApplication{UserID: 101 + i, IdempotencyKey: status, Status: status, ProcessingBy: 990001}).Error)
	}
	read := func(role int, accessToken bool) map[string]*int64 {
		c, w := newGroupRenameContext(t, http.MethodGet, "/api/data/admin-overview", nil, 1)
		c.Set("role", role)
		c.Set("use_access_token", accessToken)
		c.Request.Header.Set("Authorization", "Bearer synthetic-session")
		GetAdminOverview(c)
		require.Equal(t, 200, w.Code)
		var res struct {
			Success bool
			Message string
			Data    struct {
				OpenWork map[string]*int64 `json:"open_work"`
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &res))
		require.True(t, res.Success, res.Message)
		assert.NotContains(t, w.Body.String(), "confidential-site")
		return res.Data.OpenWork
	}
	root := read(common.RoleRootUser, false)
	require.Contains(t, root, "withdrawals")
	assert.EqualValues(t, 1, *root["withdrawals"])
	require.NotNil(t, root["invoices"])
	assert.EqualValues(t, 1, *root["invoices"])
	require.NotNil(t, root["partner_applications"])
	assert.EqualValues(t, 2, *root["partner_applications"])
	assert.Empty(t, read(common.RoleRootUser, true), "log access does not grant support, invoice or partner access")
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 990001).Update("role", common.RoleAdminUser).Error)
	admin := read(common.RoleAdminUser, false)
	assert.NotContains(t, admin, "invoices")
	assert.NotContains(t, admin, "partner_applications")
	require.NoError(t, db.Create(&model.CasbinRule{Ptype: "p", V0: authz.UserSubject(990001), V1: "partner_applications", V2: "read", V3: "allow"}).Error)
	assert.NotContains(t, read(common.RoleAdminUser, false), "partner_applications")
	require.NoError(t, db.Create(&model.CasbinRule{Ptype: "p", V0: authz.UserSubject(990001), V1: "partner_applications", V2: "review", V3: "allow"}).Error)
	require.NotNil(t, read(common.RoleAdminUser, false)["partner_applications"])
	require.NoError(t, db.Migrator().DropTable(&model.PartnerApplication{}))
	partial := read(common.RoleAdminUser, false)
	require.Contains(t, partial, "partner_applications")
	assert.Nil(t, partial["partner_applications"])
	assert.NotNil(t, partial["withdrawals"])
	require.NoError(t, db.Migrator().DropTable(&model.CasbinRule{}))
	uncertain := read(common.RoleAdminUser, false)
	require.Contains(t, uncertain, "partner_applications", "a failed permission lookup must not be mistaken for an empty queue")
	assert.Nil(t, uncertain["partner_applications"])

}

func TestAdminAutoDisabledChannelsFilterBeforePaginationPostgres(t *testing.T) {
	db := openTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	for i, status := range []int{common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled, common.ChannelStatusEnabled} {
		row := model.Channel{Name: "channel", Type: i + 1, Key: "fixture-not-for-display", Group: "default", Status: status}
		require.NoError(t, db.Create(&row).Error)
	}
	for filter, total := range map[string]int{"auto_disabled": 1, "disabled": 2, "enabled": 1} {
		c, w := newGroupRenameContext(t, http.MethodGet, "/api/channel?status="+filter+"&page_size=1&id_sort=true", nil, 1)
		GetAllChannels(c)
		var result struct {
			Success bool
			Data    struct {
				Total      int
				Items      []struct{ Status int }
				TypeCounts map[string]int `json:"type_counts"`
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		require.True(t, result.Success)
		assert.Equal(t, total, result.Data.Total, filter)
		require.Len(t, result.Data.Items, 1)
		assert.NotContains(t, w.Body.String(), "fixture-not-for-display")
		if filter == "auto_disabled" {
			assert.Equal(t, common.ChannelStatusAutoDisabled, result.Data.Items[0].Status)
			assert.Equal(t, map[string]int{"1": 1}, result.Data.TypeCounts)
		}
	}
}
