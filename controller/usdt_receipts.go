package controller

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// ListUSDTReceipts is a root-only ledger lookup. It never polls the gateway,
// changes order state, or sends the customer's payment address to the console.
func ListUSDTReceipts(c *gin.Context) {
	if c.GetInt("role") != common.RoleRootUser || c.GetInt("id") <= 0 {
		c.Status(http.StatusForbidden)
		return
	}
	query := strings.TrimSpace(c.Query("q"))
	review := c.Query("review")
	var orderID string
	var userID int
	if usdtOrderID.MatchString(strings.ToLower(query)) {
		orderID = strings.ToLower(query)
	} else if query != "" {
		id, err := strconv.Atoi(query)
		if err != nil || id <= 0 || strconv.Itoa(id) != query {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		userID = id
	}
	if review != "" && review != "1" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	now := time.Now().Unix()
	orders, err := model.ReadUSDTReceipts(c.Request.Context(), orderID, userID, review == "1", now)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, errUSDTDisabled)
		return
	}
	result := make([]gin.H, 0, len(orders))
	for _, o := range orders {
		result = append(result, gin.H{
			"id": o.ID, "user_id": o.UserID, "created_at": o.CreatedAt,
			"network": o.Network, "status": o.DisplayStatus(now),
			"amount":      decimal.New(o.AmountMinor, -2).StringFixed(2),
			"usdt_amount": o.USDTAmount, "bonus": decimal.New(o.BonusMinor, -2).StringFixed(2),
			"completed_at": o.CompletedAt,
		})
	}
	common.ApiSuccess(c, result)
}
