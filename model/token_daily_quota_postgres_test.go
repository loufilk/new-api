package model

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func cappedTokenFixture(t *testing.T, limit int) speedBillingFixture {
	t.Helper()
	f := newSpeedBillingPostgresFixture(t, 10000, 0, 0)
	f.key.DailyQuota = limit
	require.NoError(t, DB.Model(&f.key).Update("daily_quota", limit).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("token_id = ?", f.key.Id).Delete(&TokenDailyUsage{}).Error)
		require.NoError(t, DB.Where("token_id = ?", f.key.Id).Delete(&TokenDailyHold{}).Error)
	})
	return f
}

func TestDailyQuotaStrictConcurrentMidnightAndRollback(t *testing.T) {
	f := cappedTokenFixture(t, 100)
	zone := time.FixedZone("CST", 8*3600)
	midnight := time.Date(2026, time.December, 27, 0, 0, 0, 0, zone).Unix()
	day := TokenQuotaDay(midnight - 1)
	require.Equal(t, midnight-86400, day)
	receipt := BillingFinalization{TokenID: f.key.Id, UserID: f.user.Id, TokenFingerprint: BillingTokenFingerprint(f.key.Key), CreatedAt: midnight - 1}
	reserve := func(at int64, amount int) error {
		r := receipt
		r.CreatedAt = at
		return DB.Transaction(func(tx *gorm.DB) error { return ReserveBillingTokenTx(tx, &r, amount, false) })
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Go(func() { <-start; results <- reserve(midnight-1, 25) })
	}
	close(start)
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else {
			require.ErrorIs(t, err, ErrTokenDailyQuota)
		}
	}
	require.Equal(t, 4, accepted)
	require.NoError(t, LoadTokenDailyUsage(t.Context(), []*Token{&f.key}, midnight-1))
	require.EqualValues(t, 100, f.key.DailyUsedQuota)
	assert.Equal(t, midnight, f.key.DailyResetAt)
	assert.Equal(t, common.TokenStatusExhausted, f.key.EffectiveStatus(midnight-1))
	assert.Equal(t, common.TokenStatusEnabled, f.key.EffectiveStatus(midnight))
	require.NoError(t, reserve(midnight, 80))
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return ApplyBillingTokenDeltaTx(tx, &receipt, 12) }))
	require.NoError(t, LoadTokenDailyUsage(t.Context(), []*Token{&f.key}, midnight))
	assert.EqualValues(t, 80, f.key.DailyUsedQuota)
	require.NoError(t, LoadTokenDailyUsage(t.Context(), []*Token{&f.key}, midnight-1))
	assert.EqualValues(t, 88, f.key.DailyUsedQuota)
	errAbort := errors.New("fixture rollback")
	require.ErrorIs(t, DB.Transaction(func(tx *gorm.DB) error {
		if err := ReserveBillingTokenTx(tx, &receipt, 12, false); err != nil {
			return err
		}
		return errAbort
	}), errAbort)
	require.NoError(t, reserve(midnight-1, 12))
	require.ErrorIs(t, reserve(midnight, 21), ErrTokenDailyQuota)
	current, err := GetTokenById(f.key.Id)
	require.NoError(t, err)
	assert.Equal(t, 10000-180, current.RemainQuota)
	require.NoError(t, DB.Model(current).Update("remain_quota", 5).Error)
	require.ErrorIs(t, reserve(midnight, 10), ErrBillingTokenInsufficient)
	require.NoError(t, DB.Model(current).Update("unlimited_quota", true).Error)
	receipt.CreatedAt = midnight
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return ReserveBillingTokenTx(tx, &receipt, 20, true) }))
	require.ErrorIs(t, DB.Transaction(func(tx *gorm.DB) error { return ReserveBillingTokenTx(tx, &receipt, 1, true) }), ErrTokenDailyQuota)
}

func TestDailyQuotaSpeedHoldRepriceSettleReplayAndRefund(t *testing.T) {
	f := cappedTokenFixture(t, 100)
	event := f.event("daily", 60)
	event.CreatedAt = TokenQuotaDay(time.Now().Unix()) - 1
	event.DailyDay = TokenQuotaDay(event.CreatedAt)
	today := f.event("today", 90)
	today.CreatedAt = event.CreatedAt + 1
	today.DailyDay = TokenQuotaDay(today.CreatedAt)
	ctx := t.Context()
	require.NoError(t, ReserveSpeedDailyQuota(ctx, event, f.key.Key, 30))
	require.NoError(t, ReserveSpeedDailyQuota(ctx, event, f.key.Key, 80))
	require.NoError(t, ReserveSpeedDailyQuota(ctx, event, f.key.Key, 80))
	require.ErrorIs(t, ReserveSpeedDailyQuota(ctx, event, f.key.Key, 101), ErrTokenDailyQuota)
	require.NoError(t, ReserveSpeedDailyQuota(ctx, today, f.key.Key, 90))
	for range 2 {
		_, err := SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{event, event})
		require.NoError(t, err)
	}
	require.ErrorIs(t, ReserveSpeedDailyQuota(ctx, event, f.key.Key, 10), ErrBillingFinalized)
	require.NoError(t, LoadTokenDailyUsage(ctx, []*Token{&f.key}, event.CreatedAt))
	assert.EqualValues(t, 60, f.key.DailyUsedQuota)
	adjustment := event
	adjustment.EventID += ":task"
	adjustment.Adjustment = true
	adjustment.Quota = -12
	_, err := SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{adjustment, adjustment})
	require.NoError(t, err)
	require.NoError(t, LoadTokenDailyUsage(ctx, []*Token{&f.key}, event.CreatedAt))
	assert.EqualValues(t, 48, f.key.DailyUsedQuota)
	require.NoError(t, LoadTokenDailyUsage(ctx, []*Token{&f.key}, today.CreatedAt))
	assert.EqualValues(t, 90, f.key.DailyUsedQuota)
	for range 2 {
		require.NoError(t, ReleaseSpeedDailyQuota(ctx, today))
	}
	require.NoError(t, LoadTokenDailyUsage(ctx, []*Token{&f.key}, today.CreatedAt))
	assert.Zero(t, f.key.DailyUsedQuota)
	current, err := GetTokenById(f.key.Id)
	require.NoError(t, err)
	assert.Equal(t, 10000-48, current.RemainQuota)
}

func TestDailyQuotaSpeedParallelAdmissionWithoutRedis(t *testing.T) {
	f := cappedTokenFixture(t, 90)
	events := make([]SpeedBillingEvent, 6)
	for i := range events {
		events[i] = f.event(fmt.Sprintf("capped-%d", i), 30)
		events[i].CreatedAt = time.Now().Unix()
		events[i].DailyDay = TokenQuotaDay(events[i].CreatedAt)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([]error, len(events))
	for i := range events {
		wg.Go(func() { <-start; results[i] = ReserveSpeedDailyQuota(t.Context(), events[i], f.key.Key, 30) })
	}
	close(start)
	wg.Wait()
	successful := 0
	for _, err := range results {
		if err == nil {
			successful++
		} else {
			require.ErrorIs(t, err, ErrTokenDailyQuota)
		}
	}
	assert.Equal(t, 3, successful)
	assert.ErrorIs(t, ValidateUserTokenQuota(&f.key), ErrTokenDailyQuota)
	exhausted, err := GetAllUserTokens(f.key.UserId, 0, 10, common.TokenStatusExhausted)
	require.NoError(t, err)
	require.Len(t, exhausted, 1)
	require.EqualValues(t, 90, exhausted[0].DailyUsedQuota)
	require.Equal(t, common.TokenStatusEnabled, exhausted[0].Status)
}
