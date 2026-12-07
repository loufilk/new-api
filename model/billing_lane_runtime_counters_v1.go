package model

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// ProjectStatistics atomically claims original committed events, advances
// durable lane totals and aggregates the legacy User/Key/Channel display
// counters. One row per affected identity is written per bounded batch. It
// always uses the independently qualified maintenance pool, never an HTTP
// request transaction; wallet balances and Key remaining escrow are untouched.
func (r *FundedLaneRuntimeV1) ProjectStatistics(ctx context.Context, limit int) (int, error) {
	r = r.maintenanceRuntime()
	if !r.valid() {
		return 0, ErrFundedLaneV1Unavailable
	}
	store := billingLaneV1ProjectionStore{db: r.main, cap: r.store.cap}
	return store.project(ctx, limit)
}

// RepairStatisticsQueue is a bounded recovery sweep for an operator-repaired
// pending queue. Normal settlement enqueues transactionally and needs no scan.
func (r *FundedLaneRuntimeV1) RepairStatisticsQueue(ctx context.Context, limit int) (int, error) {
	r = r.maintenanceRuntime()
	if !r.valid() {
		return 0, ErrFundedLaneV1Unavailable
	}
	store := billingLaneV1ProjectionStore{db: r.main, cap: r.store.cap}
	page, err := store.discover(ctx, limit)
	return page.Enqueued, err
}

type fundedLaneV1CounterPublication struct {
	users []int
	keys  []string
}
type fundedLaneV1CounterTotal struct {
	quota, requests int64
	userID          int
	fingerprint     string
}

func applyFundedLaneV1CountersTx(tx *gorm.DB, groups map[string]*billingLaneV1ProjectionBucket) (fundedLaneV1CounterPublication, error) {
	users := map[int]*fundedLaneV1CounterTotal{}
	tokens := map[int]*fundedLaneV1CounterTotal{}
	channels := map[int]*fundedLaneV1CounterTotal{}
	add := func(target map[int]*fundedLaneV1CounterTotal, id int, b *billingLaneV1ProjectionBucket) error {
		if target[id] == nil {
			target[id] = &fundedLaneV1CounterTotal{}
		}
		x := target[id]
		if b.TotalQuota < 1 || b.RequestCount < 1 || x.quota > math.MaxInt64-b.TotalQuota || x.requests > math.MaxInt64-b.RequestCount {
			return errBillingLaneV1Projection
		}
		x.quota += b.TotalQuota
		x.requests += b.RequestCount
		return nil
	}
	for _, b := range groups {
		var grant billingLaneV1Grant
		if err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", b.LaneID, b.FundingEpoch).Take(&grant).Error; err != nil {
			return fundedLaneV1CounterPublication{}, err
		}
		if !grant.valid() || grant.Binding.Generation != b.HolderGeneration || grant.Binding.UserID != b.UserID || grant.Binding.TokenID != b.TokenID {
			return fundedLaneV1CounterPublication{}, errBillingLaneV1Projection
		}
		for _, pair := range []struct {
			m  map[int]*fundedLaneV1CounterTotal
			id int
		}{{users, b.UserID}, {tokens, b.TokenID}, {channels, b.ChannelID}} {
			if err := add(pair.m, pair.id, b); err != nil {
				return fundedLaneV1CounterPublication{}, err
			}
		}
		t := tokens[b.TokenID]
		if t.fingerprint != "" && (t.fingerprint != grant.Binding.TokenFingerprint || t.userID != b.UserID) {
			return fundedLaneV1CounterPublication{}, errBillingLaneV1Projection
		}
		t.fingerprint = grant.Binding.TokenFingerprint
		t.userID = b.UserID
	}
	ordered := func(m map[int]*fundedLaneV1CounterTotal) []int {
		ids := make([]int, 0, len(m))
		for id := range m {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return ids
	}
	// These display counters change neither a UserBase cache field nor a
	// token's identity/permissions/remaining quota. Keep their auth hashes hot;
	// the token usage endpoint reads current counters from PostgreSQL.
	var publication fundedLaneV1CounterPublication
	for _, id := range ordered(users) {
		x := users[id]
		if x.quota > common.MaxWalletQuota {
			return publication, errBillingLaneV1Projection
		}
		changed := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&User{}).Where("id=? AND used_quota BETWEEN 0 AND ? AND request_count BETWEEN 0 AND ?", id, int64(common.MaxWalletQuota)-x.quota, int64(common.MaxWalletQuota)-x.requests).
			Updates(map[string]any{"used_quota": gorm.Expr("used_quota+?", x.quota), "request_count": gorm.Expr("request_count+?", x.requests)})
		if changed.Error != nil {
			return publication, changed.Error
		}
		if changed.RowsAffected != 1 {
			return publication, errBillingLaneV1Projection
		}
		RecordBillingRootLock(tx.Statement.Context, true)
	}
	for _, id := range ordered(tokens) {
		x := tokens[id]
		var token Token
		if err := lockForUpdate(tx.Session(&gorm.Session{NewDB: true})).Unscoped().First(&token, id).Error; err != nil {
			return publication, err
		}
		RecordBillingRootLock(tx.Statement.Context, false)
		if token.UserId != x.userID || BillingTokenFingerprint(token.Key) != x.fingerprint || x.quota > common.MaxWalletQuota || token.UsedQuota < 0 || int64(token.UsedQuota) > int64(common.MaxWalletQuota)-x.quota {
			return publication, errBillingLaneV1Projection
		}
		changed := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&Token{}).Where("id=? AND used_quota=?", id, token.UsedQuota).Update("used_quota", gorm.Expr("used_quota+?", x.quota))
		if changed.Error != nil {
			return publication, changed.Error
		}
		if changed.RowsAffected != 1 {
			return publication, errBillingLaneV1Projection
		}
	}
	for _, id := range ordered(channels) {
		x := channels[id]
		changed := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&Channel{}).Where("id=? AND used_quota BETWEEN 0 AND ?", id, math.MaxInt64-x.quota).Update("used_quota", gorm.Expr("used_quota+?", x.quota))
		if changed.Error != nil {
			return publication, changed.Error
		}
		if changed.RowsAffected != 1 {
			return publication, errBillingLaneV1Projection
		}
	}
	return publication, nil
}

// Funding/return invalidation follows the acknowledged outer transaction.
// Actual balance changes retain the original quota fence and hash eviction;
// statistics-only projection returns an empty publication.
func (p fundedLaneV1CounterPublication) publish() {
	if !common.RedisEnabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, id := range p.users {
		_ = common.RDB.Del(ctx, getUserCacheKey(id)).Err()
	}
	for _, key := range p.keys {
		_ = invalidateTokenCacheForMutationContext(ctx, key)
	}
}

func fundedLaneV1TransferPublicationTx(tx *gorm.DB, ref PaidLaneV1GrantRef) (fundedLaneV1CounterPublication, error) {
	if !common.RedisEnabled {
		return fundedLaneV1CounterPublication{}, nil
	}
	publication := fundedLaneV1CounterPublication{users: []int{ref.UserID}}
	var token Token
	result := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Select("id", "user_id", "key").Where("id=? AND user_id=?", ref.TokenID, ref.UserID).Find(&token)
	if result.Error != nil {
		return publication, result.Error
	}
	if result.RowsAffected == 1 && BillingTokenFingerprint(token.Key) == ref.TokenFingerprint {
		publication.keys = []string{token.Key}
	}
	return publication, nil
}
