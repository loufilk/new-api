package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminOverviewFigures(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	ctx := t.Context()
	arrearsBefore, err := GetAdminArrears(ctx)
	require.NoError(t, err)
	channelsBefore, err := GetAdminChannelCounts(ctx)
	require.NoError(t, err)

	inside, outside := f.event("inside", 150), f.event("outside", 50)
	outside.CreatedAt = inside.CreatedAt + 3600
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{inside, outside})
	require.NoError(t, err)
	require.NoError(t, DB.Model(&f.channel).Update("status", common.ChannelStatusAutoDisabled).Error)

	bucket := inside.CreatedAt - inside.CreatedAt%900
	usage, err := GetAdminUsageTotals(ctx, bucket, bucket+3600)
	require.NoError(t, err)
	assert.Equal(t, AdminUsageTotals{Quota: 150, Requests: 1, Users: 1}, usage, "the window end is exclusive and total buckets are not added twice")

	arrears, err := GetAdminArrears(ctx)
	require.NoError(t, err)
	assert.Equal(t, arrearsBefore.Users+1, arrears.Users)
	assert.Equal(t, arrearsBefore.Quota-100, arrears.Quota)
	channels, err := GetAdminChannelCounts(ctx)
	require.NoError(t, err)
	assert.Equal(t, channelsBefore.AutoDisabled+1, channels.AutoDisabled)
}

func TestAdminOverviewExcludesReceiptsPastPartialWindow(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	first := f.event("first", 10)
	last := f.event("later", 90)
	bucket := first.CreatedAt - first.CreatedAt%900
	first.CreatedAt = bucket + 60
	last.CreatedAt = bucket + 14*60
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{first, last})
	require.NoError(t, err)
	windowEnd := bucket + 3*60 + 1
	got, err := GetAdminUsageTotals(t.Context(), bucket, windowEnd)
	require.NoError(t, err)
	exact, err := sumSpeedUsageReceipts(t.Context(), LogFilter{UserId: f.user.Id}, bucket, windowEnd-1)
	require.NoError(t, err)
	assert.Equal(t, exact.Quota, got.Quota)
	assert.Equal(t, exact.RequestCount, got.Requests)
}

func TestAdminOverviewUsesWholeBucketsAndBothEdgesOnce(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	start := int64(1800000000)
	var events []SpeedBillingEvent
	for i, offset := range []int64{59, 60, 899, 900, 1799, 1800, 1860} {
		event := f.event(string(rune('a'+i)), 10)
		event.CreatedAt = start + offset
		events = append(events, event)
	}
	refund := events[1]
	refund.EventID = "refund:" + refund.RequestID
	refund.Adjustment, refund.Quota, refund.CreatedAt = true, -5, start+1850
	_, err := SettleSpeedBillingBatch(t.Context(), append(events, refund))
	require.NoError(t, err)
	total, err := GetAdminUsageTotals(t.Context(), start+60, start+1860)
	require.NoError(t, err)
	assert.Equal(t, AdminUsageTotals{Quota: 45, Requests: 5, Users: 1}, total)
}

func TestAdminOverviewCombinesLegacyHoursAndSpeedReceiptsWithoutDoubleCounting(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	start := int64(1800000000)
	require.NoError(t, DB.Create(&[]QuotaData{
		{UserID: f.user.Id, CreatedAt: start, Count: 2, Quota: 12},
		{UserID: f.user.Id, CreatedAt: start + 3600, Count: 3, Quota: 40},
	}).Error)
	event := f.event("edge", 5)
	event.CreatedAt = start + 3601
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	got, err := GetAdminUsageTotals(t.Context(), start, start+3602)
	require.NoError(t, err)
	assert.Equal(t, AdminUsageTotals{Users: 1, Requests: 3, Quota: 17}, got)
}
