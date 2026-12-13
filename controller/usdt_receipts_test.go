package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUSDTReadOnlyReceiptLookup(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.USDTTopUpOrder{}))
	now := time.Now().Unix()
	states := []string{model.USDTReview, model.USDTCreating, model.USDTConfirming, model.USDTPending, model.USDTPaid}
	for i, state := range states {
		secretTrade := fmt.Sprintf("private-trade-%d", i)
		o := model.USDTTopUpOrder{ID: fmt.Sprintf("%032x", i+10), RequestKey: fmt.Sprintf("request-internal-%d", i), UserID: 100 + i, CreatedAt: now - 120, ExpiresAt: now - 5, Status: state, Network: "tron", USDTAmount: "0.123456", AmountMinor: 1088, BonusMinor: 123, Address: "private-address", GatewayTradeID: &secretTrade, CheckoutURL: "private-checkout", GatewayMerchant: "private-merchant"}
		require.NoError(t, db.Create(&o).Error)
	}
	for i := 0; i < 52; i++ {
		row := model.USDTTopUpOrder{ID: fmt.Sprintf("%032x", i+1000), RequestKey: fmt.Sprintf("other-order-%d", i), UserID: 888, CreatedAt: now - 2, Network: "bsc", AmountMinor: 100, Status: model.USDTPending, ExpiresAt: now + 900}
		require.NoError(t, db.Create(&row).Error)
	}
	request := func(role int, params string, want int) []map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/option/usdt/orders"+params, nil)
		c.Set("role", role)
		c.Set("id", 1)
		ListUSDTReceipts(c)
		c.Writer.WriteHeaderNow()
		require.Equal(t, want, rec.Code)
		for _, key := range []string{"private-", "request-internal", "checkout_url", "gateway_merchant", "tx_id", "address"} {
			require.NotContains(t, rec.Body.String(), key)
		}
		if want != 200 {
			return nil
		}
		var response struct {
			Success bool
			Data    []map[string]any
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		require.True(t, response.Success)
		return response.Data
	}
	request(common.RoleAdminUser, "", 403)
	request(common.RoleCommonUser, "?q=100", 403)
	request(common.RoleRootUser, "?q=foo", 400)
	request(common.RoleRootUser, "?q=-1", 400)
	request(common.RoleRootUser, "?review=2", 400)
	require.Len(t, request(common.RoleRootUser, "", 200), 50)
	review := request(common.RoleRootUser, "?review=1", 200)
	require.Len(t, review, 3)
	for _, row := range review {
		require.Equal(t, model.USDTReview, row["status"])
	}
	found := request(common.RoleRootUser, "?q="+strings.Repeat("0", 31)+"A", 200)
	require.Len(t, found, 1)
	require.Equal(t, "10.88", found[0]["amount"])
	require.Equal(t, "1.23", found[0]["bonus"])
	require.Equal(t, "0.123456", found[0]["usdt_amount"])
	require.Equal(t, model.USDTExpired, request(common.RoleRootUser, "?q=103", 200)[0]["status"])
	require.Empty(t, request(common.RoleRootUser, "?q=103&review=1", 200))
	require.Empty(t, request(common.RoleRootUser, "?q=999", 200))
	var unchanged model.USDTTopUpOrder
	require.NoError(t, db.Where("user_id = ?", 101).First(&unchanged).Error)
	require.Equal(t, model.USDTCreating, unchanged.Status)
}

func TestUSDTSetupDoesNotExposeMerchantSecrets(t *testing.T) {
	for _, key := range []string{"USDT_GMPAY_ORIGIN", "USDT_GMPAY_PID", "USDT_GMPAY_SECRET", "USDT_CALLBACK_ORIGIN"} {
		t.Setenv(key, "")
	}
	t.Setenv("USDT_GMPAY_SECRET", "private-merchant-secret")
	t.Setenv("USDT_CALLBACK_ORIGIN", "https://merchant.example/")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	replyUSDTConfig(c, usdtConfig{}, false)
	require.NotContains(t, rec.Body.String(), "private-merchant-secret")
	require.Contains(t, rec.Body.String(), "USDT_GMPAY_ORIGIN")
	require.Contains(t, rec.Body.String(), "USDT_GMPAY_PID")
	require.NotContains(t, rec.Body.String(), "USDT_GMPAY_SECRET")
	require.Contains(t, rec.Body.String(), "https://merchant.example/api/user/usdt/notify")
}
