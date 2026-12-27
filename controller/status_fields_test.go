package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Product bonus fields moved to the console public-config endpoint. /api/status
// must not re-expose them, and it must not surface the retired freeze/affiliate
// fields or passkey origins either.
func TestGetStatusKeepsProductBonusAndAuthFieldsOut(t *testing.T) {
	originalOptionMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = originalOptionMap })

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

	GetStatus(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	for _, absent := range []string{
		"signup_bonus_enabled",
		"signup_bonus_quota",
		"referral_bonus_enabled",
		"referral_bonus_rate",
		"referral_bonus_freeze_days",
		"affiliate_reward_enabled",
		"affiliate_reward_rate",
		"affiliate_freeze_days",
		"affiliate_min_withdraw_quota",
		"passkey_origins",
	} {
		assert.NotContains(t, payload.Data, absent)
	}
	assert.Contains(t, payload.Data, "register_enabled")
	assert.Contains(t, payload.Data, "quota_per_unit")
}

func TestGetStatusHidesInvoiceCenterWhenSettingsDatabaseIsUnavailable(t *testing.T) {
	t.Setenv("CUSTOMER_INVOICE_ENABLED", "")
	t.Setenv("CUSTOMER_INVOICE_EPAY_MERCHANT_SCOPE", "")

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

	GetStatus(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.Equal(t, false, payload.Data["customer_invoice_center_visible"], "status must fail closed when invoice settings cannot be read")
	assert.Equal(t, false, payload.Data["customer_invoice_enabled"])
}

func TestGetStatusReflectsPersistedInvoiceCenterSwitchPostgres(t *testing.T) {
	db := setupNewUserBenefitControllerPostgres(t)
	require.NoError(t, db.AutoMigrate(model.CustomerInvoiceModels()...))
	t.Setenv("CUSTOMER_INVOICE_ENABLED", "")
	t.Setenv("CUSTOMER_INVOICE_EPAY_MERCHANT_SCOPE", "")
	root := createNewUserBenefitControllerUser(t, db, "invoice-center-root", false)
	require.NoError(t, db.Model(&root).Update("role", common.RoleRootUser).Error)

	readStatus := func() map[string]any {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
		GetStatus(context)
		require.Equal(t, http.StatusOK, recorder.Code)
		var payload struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
		return payload.Data
	}
	settings, err := model.GetCustomerInvoiceSettings(t.Context())
	require.NoError(t, err)
	status := readStatus()
	assert.Equal(t, true, status["customer_invoice_center_visible"], "no merchant or payment rail is needed for the default navigation entry")
	assert.Equal(t, false, status["customer_invoice_enabled"], "unconfigured merchant must keep intake disabled")
	t.Setenv("CUSTOMER_INVOICE_EPAY_MERCHANT_SCOPE", "invoice-status-fixture")
	assert.Equal(t, true, readStatus()["customer_invoice_enabled"])
	settings.CenterEnabled = false
	settings, err = model.UpdateCustomerInvoiceSettings(t.Context(), root.Id, settings)
	require.NoError(t, err)
	status = readStatus()
	assert.Equal(t, false, status["customer_invoice_center_visible"])
	assert.Equal(t, false, status["customer_invoice_enabled"])
	settings.CenterEnabled = true
	_, err = model.UpdateCustomerInvoiceSettings(t.Context(), root.Id, settings)
	require.NoError(t, err)
	t.Setenv("CUSTOMER_INVOICE_ENABLED", "false")
	status = readStatus()
	assert.Equal(t, false, status["customer_invoice_center_visible"], "the environment override remains a hard shutdown")
	assert.Equal(t, false, status["customer_invoice_enabled"])
}

func TestGetStatusOnlyReturnsPublicAnnouncementFields(t *testing.T) {
	cfg := console_setting.GetConsoleSetting()
	original := *cfg
	t.Cleanup(func() { *cfg = original })
	cfg.AnnouncementsEnabled = true
	cfg.Announcements = `[{"id":1,"content":"Older","publishDate":"2026-11-01T00:00:00Z"},{"id":2,"content":"Maintenance","extra":"In progress","type":"warning","publishDate":"2026-12-01T00:00:00Z","group":"private-routing-canary","internal":{"source":"admin-canary"}}]`
	stored := cfg.Announcements
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	GetStatus(c)
	require.Equal(t, 200, w.Code)
	var response struct {
		Data struct{ Announcements []map[string]any }
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
	require.Len(t, response.Data.Announcements, 2)
	require.Equal(t, map[string]any{"id": float64(2), "content": "Maintenance", "type": "warning", "extra": "In progress", "publishDate": "2026-12-01T00:00:00Z"}, response.Data.Announcements[0])
	require.NotContains(t, w.Body.String(), "canary")
	require.Equal(t, stored, cfg.Announcements, "private editing metadata must survive the public read")
}
