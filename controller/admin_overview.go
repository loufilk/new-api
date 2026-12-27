package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

const adminOverviewMaxWindow = 48 * time.Hour

type adminOverview struct {
	SampledAt int64                    `json:"sampled_at"`
	DayStart  int64                    `json:"day_start"`
	Today     model.AdminUsageTotals   `json:"today"`
	Yesterday model.AdminUsageTotals   `json:"yesterday"`
	TopUps    []model.AdminTopUpTotal  `json:"top_ups"`
	Channels  model.AdminChannelCounts `json:"channels"`
	Arrears   model.AdminArrears       `json:"arrears"`
	Tickets   int64                    `json:"tickets_awaiting_reply"`
	// Omitted work queues are not available to this actor. A nil count is
	// an authorized queue that could not be read.
	OpenWork map[string]*int64 `json:"open_work,omitempty"`
	// Null means the source could not be read, which is not the same as zero.
	Errors        *int64 `json:"errors"`
	BillingFailed *int64 `json:"billing_failed"`
}

// GetAdminOverview returns the site-wide figures an operator checks first. The
// caller sends the start of its local day so "today" matches the viewer.
func GetAdminOverview(c *gin.Context) {
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if raw := c.Query("day_start"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value > now.Unix() || value < now.Add(-adminOverviewMaxWindow).Unix() {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		dayStart = time.Unix(value, 0)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	overview, err := loadAdminOverview(ctx, dayStart, now)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	overview.OpenWork = adminOpenWork(ctx, c)
	common.ApiSuccess(c, overview)
}

func loadAdminOverview(ctx context.Context, dayStart, now time.Time) (adminOverview, error) {
	start, end := dayStart.Unix(), now.Unix()+1
	const day = int64(24 * 60 * 60)
	overview := adminOverview{SampledAt: now.Unix(), DayStart: start}
	var err error
	if overview.Today, err = model.GetAdminUsageTotals(ctx, start, end); err != nil {
		return overview, err
	}
	if overview.Yesterday, err = model.GetAdminUsageTotals(ctx, start-day, end-day); err != nil {
		return overview, err
	}
	if overview.TopUps, err = model.GetAdminTopUpTotals(ctx, start); err != nil {
		return overview, err
	}
	if overview.Channels, err = model.GetAdminChannelCounts(ctx); err != nil {
		return overview, err
	}
	if overview.Arrears, err = model.GetAdminArrears(ctx); err != nil {
		return overview, err
	}
	if overview.Tickets, err = model.CountSupportTicketsAwaitingReply(ctx); err != nil {
		return overview, err
	}
	// Logs and the billing queue may live on other servers. Losing one of them
	// must not hide the figures above.
	if count, countErr := model.CountErrorLogs(ctx, start); countErr != nil {
		common.SysError("admin overview: error log count unavailable: " + common.MaskSensitiveLogInfo(countErr.Error()))
	} else {
		overview.Errors = &count
	}
	if failed, failedErr := model.CountFailedSpeedBilling(ctx); failedErr != nil {
		common.SysError("admin overview: failed billing count unavailable: " + common.MaskSensitiveLogInfo(failedErr.Error()))
	} else {
		overview.BillingFailed = &failed.Total
	}
	return overview, nil
}

// The overview also accepts log:read personal tokens. They must not inherit
// the session-only support, invoice and partner review scopes.
func adminOpenWork(ctx context.Context, c *gin.Context) map[string]*int64 {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	id, role := c.GetInt("id"), c.GetInt("role")
	_, pat := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || identity.UserID != id || role < common.RoleAdminUser || pat || c.GetBool("use_access_token") {
		return nil
	}
	work := map[string]*int64{}
	put := func(queue string, total int64, err error) {
		if err != nil {
			common.SysError("admin overview: " + queue + " count unavailable: " + common.MaskSensitiveLogInfo(err.Error()))
			work[queue] = nil
			return
		}
		work[queue] = &total
	}
	count, err := model.CountPendingSupportWithdrawals(ctx)
	put("withdrawals", count, err)
	if role == common.RoleRootUser && c.GetHeader("Authorization") != "" {
		count, err = model.CountPendingCustomerInvoices(ctx, id)
		put("invoices", count, err)
	}
	for _, permission := range []authz.Permission{authz.PartnerApplicationRead, authz.PartnerApplicationReview} {
		allowed, err := authz.CanInTx(model.DB.WithContext(ctx), id, role, permission)
		if err != nil {
			// A permission service failure is not proof of either access or an empty queue.
			put("partner_applications", 0, err)
			return work
		}
		if !allowed {
			return work
		}
	}
	count, err = model.CountPendingPartnerApplications(ctx)
	put("partner_applications", count, err)
	return work
}
