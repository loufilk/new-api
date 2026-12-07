package model

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// These caches contain routing policy, never credentials or authentication
// decisions. Every request still checks its authenticated user's permissions.
// Local policy writes invalidate immediately; other nodes re-read within one
// second, and group namespace changes also change the cache key.
const speedPolicyCacheTTL = time.Second

var errSpeedPolicyCacheBusy = errors.New("group policy cache is busy")

type speedPolicyKey struct {
	database   *gorm.DB
	userID     int
	revision   int64
	generation uint64
}

type speedPolicyEntry[T any] struct {
	value   T
	expires time.Time
}

type speedPolicyCache[T any] struct {
	mu         sync.Mutex
	entries    map[speedPolicyKey]speedPolicyEntry[T]
	generation uint64
	loads      singleflight.Group
	slots      chan struct{}
}

func newSpeedPolicyCache[T any]() *speedPolicyCache[T] {
	return &speedPolicyCache[T]{entries: make(map[speedPolicyKey]speedPolicyEntry[T]), slots: make(chan struct{}, 64)}
}

func (cache *speedPolicyCache[T]) invalidate() {
	cache.mu.Lock()
	cache.generation++
	clear(cache.entries)
	cache.mu.Unlock()
}

func (cache *speedPolicyCache[T]) lookup(key speedPolicyKey) (T, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, found := cache.entries[key]
	if found && time.Now().Before(entry.expires) && key.generation == cache.generation {
		return entry.value, true
	}
	delete(cache.entries, key)
	var zero T
	return zero, false
}

func (cache *speedPolicyCache[T]) get(ctx context.Context, database *gorm.DB, userID int, load func(context.Context, *gorm.DB, int) (T, error)) (T, error) {
	var zero T
	if database == nil {
		return zero, ErrGroupConfigChanged
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	cache.mu.Lock()
	key := speedPolicyKey{database: database, userID: userID, revision: groupConfigAppliedVersion.Load(), generation: cache.generation}
	cache.mu.Unlock()
	if value, found := cache.lookup(key); found {
		return value, nil
	}
	flightKey := fmt.Sprintf("%p/%d/%d/%d", key.database, key.userID, key.revision, key.generation)
	result := cache.loads.DoChan(flightKey, func() (any, error) {
		if value, found := cache.lookup(key); found {
			return value, nil
		}
		select {
		case cache.slots <- struct{}{}:
			defer func() { <-cache.slots }()
		default:
			return zero, errSpeedPolicyCacheBusy
		}
		// A cancelled leader must not cancel another request's coalesced read.
		// A separate deadline bounds the database work after all callers leave.
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		value, err := load(bounded, database, userID)
		if err != nil {
			return zero, err
		}
		cache.mu.Lock()
		if key.generation == cache.generation && key.revision == groupConfigAppliedVersion.Load() {
			if len(cache.entries) >= 4096 {
				for staleKey := range cache.entries {
					delete(cache.entries, staleKey)
					break
				}
			}
			cache.entries[key] = speedPolicyEntry[T]{value: value, expires: time.Now().Add(speedPolicyCacheTTL)}
		}
		cache.mu.Unlock()
		return value, nil
	})
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case result := <-result:
		if result.Err != nil {
			return zero, result.Err
		}
		return result.Val.(T), nil
	}
}

var speedGroupPricingCache = newSpeedPolicyCache[*UserGroupPricing]()
var speedGroupEntitlementsCache = newSpeedPolicyCache[[]string]()
var speedCallInterceptionCache = newSpeedPolicyCache[*UserCallInterception]()

func loadSpeedUserGroupPricing(ctx context.Context, database *gorm.DB, userID int) (*UserGroupPricing, error) {
	policy := &UserGroupPricing{UserID: userID, Ratios: map[string]float64{}}
	if err := database.WithContext(ctx).Where("user_id = ?", userID).Limit(1).Find(policy).Error; err != nil {
		return nil, ErrUserGroupPricingUnavailable
	}
	if err := policy.decodeRatios(); err != nil {
		return nil, err
	}
	return policy, nil
}

func getSpeedUserGroupPricing(ctx context.Context, userID int) (*UserGroupPricing, error) {
	policy, err := speedGroupPricingCache.get(ctx, DB, userID, loadSpeedUserGroupPricing)
	if err != nil {
		return nil, err
	}
	// The caller freezes a per-request resolved map. Never let it mutate the
	// cached policy or another request's pricing snapshot.
	copy := *policy
	copy.Ratios = maps.Clone(policy.Ratios)
	copy.frozen = nil
	return &copy, nil
}

func loadSpeedUserGroupEntitlements(ctx context.Context, database *gorm.DB, userID int) ([]string, error) {
	return listUserExclusiveGroups(database.WithContext(ctx), userID)
}

func getSpeedUserGroupEntitlements(ctx context.Context, userID int) ([]string, error) {
	groups, err := speedGroupEntitlementsCache.get(ctx, DB, userID, loadSpeedUserGroupEntitlements)
	return slices.Clone(groups), err
}

func loadSpeedUserCallInterception(ctx context.Context, database *gorm.DB, userID int) (*UserCallInterception, error) {
	policy := &UserCallInterception{UserID: userID}
	err := database.WithContext(ctx).Session(&gorm.Session{Logger: database.Logger.LogMode(gormlogger.Silent)}).
		Where("user_id = ?", userID).Take(policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return policy, nil
	}
	return policy, err
}

func getSpeedUserCallInterception(ctx context.Context, userID int) (*UserCallInterception, error) {
	policy, err := speedCallInterceptionCache.get(ctx, DB, userID, loadSpeedUserCallInterception)
	if err != nil {
		return nil, err
	}
	copy := *policy
	return &copy, nil
}
