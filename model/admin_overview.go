package model

import (
	"context"

	"github.com/QuantumNous/new-api/common"
)

// AdminUsageTotals sums site-wide accounting for one half-open time window.
type AdminUsageTotals struct {
	Quota    int64 `json:"quota"`
	Requests int64 `json:"requests"`
	Users    int64 `json:"users"`
}

// AdminTopUpTotal keeps payment currencies apart: receipts in different
// currencies must never be added together.
type AdminTopUpTotal struct {
	Currency    string `json:"currency"`
	Exponent    int    `json:"exponent"`
	AmountMinor int64  `json:"amount_minor"`
	Orders      int64  `json:"orders"`
}

type AdminChannelCounts struct {
	Enabled          int64 `json:"enabled"`
	ManuallyDisabled int64 `json:"manually_disabled"`
	AutoDisabled     int64 `json:"auto_disabled"`
}

type AdminArrears struct {
	Users int64 `json:"users"`
	Quota int64 `json:"quota"`
}

func GetAdminUsageTotals(ctx context.Context, start, end int64) (AdminUsageTotals, error) {
	var totals AdminUsageTotals
	err := quotaDataReadTable(ctx).
		Select("COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(count), 0) AS requests, COUNT(DISTINCT CASE WHEN count > 0 THEN user_id END) AS users").
		Where("created_at >= ? AND created_at < ?", start, end).Scan(&totals).Error
	return totals, err
}

// CountErrorLogs reads the log database, which may be separate or unavailable.
func CountErrorLogs(ctx context.Context, start int64) (int64, error) {
	var count int64
	err := LOG_DB.WithContext(ctx).Table("logs").Where("created_at >= ? AND type = ?", start, LogTypeError).Count(&count).Error
	return count, err
}

func GetAdminTopUpTotals(ctx context.Context, start int64) ([]AdminTopUpTotal, error) {
	totals := make([]AdminTopUpTotal, 0)
	err := DB.WithContext(ctx).Model(&TopUp{}).
		Select("paid_currency AS currency, paid_currency_exponent AS exponent, COALESCE(SUM(paid_amount_minor), 0) AS amount_minor, COUNT(*) AS orders").
		Where("status = ? AND complete_time >= ?", common.TopUpStatusSuccess, start).
		Group("paid_currency, paid_currency_exponent").Order("orders DESC").Scan(&totals).Error
	return totals, err
}

func GetAdminChannelCounts(ctx context.Context) (AdminChannelCounts, error) {
	var rows []struct {
		Status int
		Total  int64
	}
	var counts AdminChannelCounts
	if err := DB.WithContext(ctx).Model(&Channel{}).Select("status, COUNT(*) AS total").Group("status").Scan(&rows).Error; err != nil {
		return counts, err
	}
	for _, row := range rows {
		switch row.Status {
		case common.ChannelStatusEnabled:
			counts.Enabled = row.Total
		case common.ChannelStatusManuallyDisabled:
			counts.ManuallyDisabled = row.Total
		case common.ChannelStatusAutoDisabled:
			counts.AutoDisabled = row.Total
		}
	}
	return counts, nil
}

// GetAdminArrears reports wallets that asynchronous settlement has taken below
// zero. Deleted accounts are excluded by the model's soft-delete scope.
func GetAdminArrears(ctx context.Context) (AdminArrears, error) {
	var arrears AdminArrears
	err := DB.WithContext(ctx).Model(&User{}).
		Select("COUNT(*) AS users, COALESCE(SUM(quota), 0) AS quota").Where("quota < 0").Scan(&arrears).Error
	return arrears, err
}

func CountSupportTicketsAwaitingReply(ctx context.Context) (int64, error) {
	var count int64
	err := DB.WithContext(ctx).Model(&SupportTicket{}).Where("admin_unread = ?", true).Count(&count).Error
	return count, err
}
