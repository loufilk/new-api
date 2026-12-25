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
