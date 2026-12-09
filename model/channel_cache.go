package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/samber/lo"
)

var group2model2channels map[string]map[string][]int // enabled channel
var channelsIDM map[int]*Channel                     // all channels include disabled
// channel2advancedCustomConfig caches parsed Advanced Custom (type 58) configs so
// path-aware selection avoids re-parsing JSON per request. Refreshed on full sync.
var channel2advancedCustomConfig map[int]*kitdto.AdvancedCustomConfig
var channelSyncLock sync.RWMutex

// Serialize refreshes, but never hold the cache read/write lock during SQL IO.
var channelRefreshLock sync.Mutex

// Anchor entries to published ID slices; never key them by request paths or plugin names.
// Invalidation and publication happen under channelSyncLock; concurrent readers may warm a table.
var channelRouteTables sync.Map // map[channelRouteCacheKey]*cachedChannelRoutes

type channelRouteCacheKey struct {
	first  *int
	subset bool
}

type cachedChannelRoutes struct {
	channelRouteTable
	ordinary bool
	members  []int // immutable filtered IDs; nil for the complete list
}

var channelCacheRevision uint64 // protected by channelSyncLock
var channelCacheLastRefresh atomic.Int64
var channelCacheRefreshFailures atomic.Uint64

// ErrChannelCacheStale means routing data is temporarily unavailable, not that
// a channel was deleted. Existing upstream tasks must remain pending for retry.
var ErrChannelCacheStale = errors.New("channel cache snapshot exceeded staleness budget")

// ErrChannelCacheMiss is snapshot absence, not proof of database deletion.
var ErrChannelCacheMiss = errors.New("channel is absent from cache snapshot")

// ChannelCacheHealth exposes counters, not channel IDs, keys, or DSNs.
func ChannelCacheHealth() (lastSuccess time.Time, failures uint64) {
	if ts := channelCacheLastRefresh.Load(); ts != 0 {
		lastSuccess = time.Unix(0, ts)
	}
	return lastSuccess, channelCacheRefreshFailures.Load()
}

func channelCacheExpired() bool {
	last := channelCacheLastRefresh.Load()
	// An uninitialized cache is handled by startup's explicit refresh. Tests and
	// embedded hosts that seed their own cache retain the existing API contract.
	if last == 0 {
		return false
	}
	defaultSeconds := max(300, min(common.SyncFrequency, 28800)*3)
	seconds := common.GetEnvOrDefault("CHANNEL_CACHE_MAX_STALE_SECONDS", defaultSeconds)
	if seconds <= 0 || seconds > 86400 {
		seconds = defaultSeconds
	}
	return time.Since(time.Unix(0, last)) > time.Duration(seconds)*time.Second
}

func InitChannelCache() {
	if err := RefreshChannelCache(context.Background()); err != nil {
		common.SysError("channel cache refresh failed; previous snapshot retained: " + common.MaskSensitiveLogInfo(err.Error()))
	}
}

// RefreshChannelCache publishes only a fully loaded and validated snapshot.
// On failure readers retain the previous snapshot for a bounded time, then
// fail closed after the staleness budget instead of serving revoked routes forever.
func RefreshChannelCache(ctx context.Context) (err error) {
	channelRefreshLock.Lock()
	defer channelRefreshLock.Unlock()
	defer func() {
		if err != nil {
			channelCacheRefreshFailures.Add(1)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !common.MemoryCacheEnabled {
		InvalidatePricingCache()
		rebuildTaskAliasView()
		return nil
	}
	if DB == nil {
		return errors.New("channel cache database is not initialized")
	}
	channelSyncLock.RLock()
	revision := channelCacheRevision
	channelSyncLock.RUnlock()
	newChannelId2channel := make(map[int]*Channel)
	newChannel2advancedCustomConfig := make(map[int]*kitdto.AdvancedCustomConfig)
	var channels []*Channel
	if err := DB.WithContext(ctx).Find(&channels).Error; err != nil {
		return fmt.Errorf("load channels: %w", err)
	}
	for _, channel := range channels {
		newChannelId2channel[channel.Id] = channel
		if channel.Type == constant.ChannelTypeAdvancedCustom {
			if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
				newChannel2advancedCustomConfig[channel.Id] = config
			}
		}
	}
	// A live route needs both the channel configuration and a published, enabled
	// ability. Read just the relation keys/status; priority and weight come from channels.
	var links []struct {
		Group, Model string
		ChannelId    int
		Enabled      bool
	}
	if err := DB.WithContext(ctx).Model(&Ability{}).Select("group", "model", "channel_id", "enabled").Find(&links).Error; err != nil {
		return fmt.Errorf("load channel abilities: %w", err)
	}
	newGroup2model2channels := make(map[string]map[string][]int)
	for _, link := range links {
		if _, ok := newGroup2model2channels[link.Group]; !ok {
			newGroup2model2channels[link.Group] = make(map[string][]int)
		}
	}
	type configuredScope struct {
		groups map[string]bool
		models map[string]bool
	}
	scopes := make(map[int]configuredScope)
	for _, channel := range channels {
		if channel.Status != common.ChannelStatusEnabled {
			continue
		}
		names := channel.GetModels()
		if len(names) == 0 {
			continue
		}
		scope := configuredScope{groups: make(map[string]bool), models: make(map[string]bool, len(names))}
		for group := range strings.SplitSeq(string(channel.Group), ",") {
			if newGroup2model2channels[group] == nil {
				return fmt.Errorf("channel %d references a group absent from abilities", channel.Id)
			}
			scope.groups[group] = true
		}
		for _, name := range names {
			scope.models[name] = true
		}
		scopes[channel.Id] = scope
	}
	for _, link := range links {
		scope := scopes[link.ChannelId]
		if link.Enabled && scope.groups[link.Group] && scope.models[link.Model] {
			routes := newGroup2model2channels[link.Group]
			routes[link.Model] = append(routes[link.Model], link.ChannelId)
		}
	}

	// sort by priority
	for group, model2channels := range newGroup2model2channels {
		for model, channels := range model2channels {
			sort.Slice(channels, func(i, j int) bool {
				return newChannelId2channel[channels[i]].GetPriority() > newChannelId2channel[channels[j]].GetPriority()
			})
			newGroup2model2channels[group][model] = channels
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// Key selection locks a channel's polling mutex before channelSyncLock.
	// Preserve that order and lock IDs in a stable order while carrying the
	// in-memory cursor forward; no SQL or pricing-cache work occurs under them.
	var pollingIDs []int
	for id, channel := range newChannelId2channel {
		if channel.ChannelInfo.IsMultiKey {
			channel.Keys = channel.GetKeys()
			if channel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
				pollingIDs = append(pollingIDs, id)
			}
		}
	}
	sort.Ints(pollingIDs)
	pollingLocks := make([]*sync.Mutex, 0, len(pollingIDs))
	for _, id := range pollingIDs {
		lock := GetChannelPollingLock(id)
		lock.Lock()
		pollingLocks = append(pollingLocks, lock)
	}
	channelSyncLock.Lock()
	if revision != channelCacheRevision {
		channelSyncLock.Unlock()
		for i := len(pollingLocks) - 1; i >= 0; i-- {
			pollingLocks[i].Unlock()
		}
		return errors.New("channel state changed during refresh; retry on next reconciliation")
	}
	group2model2channels = newGroup2model2channels
	for i, channel := range newChannelId2channel {
		if channel.ChannelInfo.IsMultiKey {
			if channel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
				if oldChannel, ok := channelsIDM[i]; ok {
					// 存在旧的渠道，如果是多key且轮询，保留轮询索引信息
					if oldChannel.ChannelInfo.IsMultiKey && oldChannel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
						channel.ChannelInfo.MultiKeyPollingIndex = oldChannel.ChannelInfo.MultiKeyPollingIndex
					}
				}
			}
		}
	}
	channelsIDM = newChannelId2channel
	channel2advancedCustomConfig = newChannel2advancedCustomConfig
	channelCacheRevision++
	channelRouteTables.Clear()
	channelCacheLastRefresh.Store(time.Now().UnixNano())
	channelSyncLock.Unlock()
	for i := len(pollingLocks) - 1; i >= 0; i-- {
		pollingLocks[i].Unlock()
	}
	// Lock ordering: InvalidatePricingCache acquires updatePricingLock, and
	// GetPricing (holding updatePricingLock) nests channelSyncLock.RLock via
	// loadPricingAdvancedCustomConfigs. channelSyncLock MUST be released before
	// invalidating the pricing cache, otherwise the reversed order deadlocks.
	InvalidatePricingCache()
	rebuildTaskAliasView()
	common.SysLog("channels synced from database")
	return nil
}

func SyncChannelCache(frequency int) {
	RunChannelCacheSync(context.Background(), frequency)
}

func RunChannelCacheSync(ctx context.Context, frequency int) {
	if frequency <= 0 {
		frequency = 60
	}
	interval := time.Duration(frequency) * time.Second
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			if err := RefreshChannelCache(ctx); err != nil && ctx.Err() == nil {
				common.SysError("channel cache refresh failed; retaining previous snapshot: " + common.MaskSensitiveLogInfo(err.Error()))
			}
			timer.Reset(interval)
		}
	}
}

// Keep one full and at most one subset table per published list. Requests with
// dynamic constraints re-run every filter. A subset can reuse the weight table
// only if the surviving IDs match exactly (including order and multiplicity).
func cachedRouteCandidates(ids []int, model string, filters []dto.ChannelFilter) ([]int, *cachedChannelRoutes) {
	var full *cachedChannelRoutes
	if len(ids) > 1 {
		if v, ok := channelRouteTables.Load(channelRouteCacheKey{first: &ids[0]}); ok {
			full = v.(*cachedChannelRoutes)
			if len(filters) == 0 || full.ordinary && !slices.ContainsFunc(filters, func(f dto.ChannelFilter) bool { return !ordinaryRelayFilter(f) }) {
				return ids, full
			}
		}
	}
	kept, _ := filterCandidateIDs(ids, model, filters)
	if len(kept) == len(ids) {
		return kept, full
	}
	if len(kept) > 1 {
		if v, ok := channelRouteTables.Load(channelRouteCacheKey{first: &ids[0], subset: true}); ok {
			subset := v.(*cachedChannelRoutes)
			if slices.Equal(kept, subset.members) {
				return kept, subset
			}
		}
	}
	return kept, nil
}

func GetRandomSatisfiedChannel(
	group string,
	model string,
	retry int,
	filters []dto.ChannelFilter,
) (*Channel, error) {
	// if memory cache is disabled, get channel directly from database
	if !common.MemoryCacheEnabled {
		return GetChannel(group, model, retry, filters)
	}

	if channelCacheExpired() {
		return nil, ErrChannelCacheStale
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	// First, try to find channels with the exact model name.
	ids := group2model2channels[group][model]
	channels, plan := cachedRouteCandidates(ids, model, filters)

	// If no channels found, try to find channels with the normalized model name.
	if len(channels) == 0 {
		normalizedModel := ratio_setting.RoutingMatchModelName(model)
		ids = group2model2channels[group][normalizedModel]
		channels, plan = cachedRouteCandidates(ids, model, filters)
	}

	if len(channels) == 0 {
		return nil, nil
	}

	if len(channels) == 1 {
		if ch := channelsIDM[channels[0]]; ch != nil {
			return ch, nil
		}
	}
	if plan != nil {
		return channelsIDM[plan.pick(retry)], nil
	}
	ordinary := true
	routes := make([]channelRoute, 0, len(channels))
	for _, id := range channels {
		ch := channelsIDM[id]
		if ch == nil {
			return nil, fmt.Errorf("database consistency error: channel #%d does not exist, please contact the administrator", id)
		}
		ordinary = ordinary && acceptsOrdinaryRelay(ch.Type)
		routes = append(routes, channelRoute{id: id, priority: ch.GetPriority(), weight: routeWeight{lo: uint64(lo.FromPtr(ch.Weight))}})
	}
	table := compileChannelRoutes(routes, 0)
	key := channelRouteCacheKey{first: &ids[0], subset: len(channels) != len(ids)}
	entry := &cachedChannelRoutes{channelRouteTable: table, ordinary: ordinary}
	if key.subset {
		entry.members = channels
	}
	channelRouteTables.Store(key, entry)
	return channelsIDM[table.pick(retry)], nil
}

func CacheGetChannel(id int) (*Channel, error) {
	if !common.MemoryCacheEnabled {
		return GetChannelById(id, true)
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	return cachedChannelLocked(id)
}

// cachedChannelLocked requires channelSyncLock (read or write).
func cachedChannelLocked(id int) (*Channel, error) {
	if channelCacheExpired() {
		return nil, ErrChannelCacheStale
	}
	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("channel #%d is absent from cache: %w", id, ErrChannelCacheMiss)
	}
	return c, nil
}

func CacheGetChannelInfo(id int) (*ChannelInfo, error) {
	c, err := CacheGetChannel(id)
	if err != nil {
		return nil, err
	}
	return &c.ChannelInfo, nil
}

func CacheUpdateChannelStatus(id int, status int) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	setCachedChannelStatusLocked(id, status)
}

func setCachedChannelStatusLocked(id, status int) {
	channelCacheRevision++
	channelRouteTables.Clear()
	if channel, ok := channelsIDM[id]; ok {
		channel.Status = status
	}
	if status != common.ChannelStatusEnabled {
		// delete the channel from group2model2channels
		for _, model2channels := range group2model2channels {
			for model, ids := range model2channels {
				model2channels[model] = slices.DeleteFunc(ids, func(candidate int) bool { return candidate == id })
			}
		}
	}
}

func CacheUpdateChannel(channel *Channel) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	if channel == nil {
		channelSyncLock.Unlock()
		return
	}

	channelCacheRevision++
	channelRouteTables.Clear()
	if channelsIDM == nil {
		channelsIDM = make(map[int]*Channel)
	}
	if oldChannel, ok := channelsIDM[channel.Id]; ok {
		logger.LogDebug(nil, "CacheUpdateChannel before: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, oldChannel.ChannelInfo.MultiKeyPollingIndex)
	}
	channelsIDM[channel.Id] = channel
	if channel2advancedCustomConfig == nil {
		channel2advancedCustomConfig = make(map[int]*kitdto.AdvancedCustomConfig)
	}
	delete(channel2advancedCustomConfig, channel.Id)
	if channel.Type == constant.ChannelTypeAdvancedCustom {
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			channel2advancedCustomConfig[channel.Id] = config
		}
	}
	logger.LogDebug(nil, "CacheUpdateChannel after: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, channel.ChannelInfo.MultiKeyPollingIndex)
	// Lock ordering: do NOT hold channelSyncLock while calling
	// InvalidatePricingCache. GetPricing acquires updatePricingLock first and then
	// channelSyncLock.RLock (via loadPricingAdvancedCustomConfigs); acquiring
	// updatePricingLock while holding channelSyncLock would be an AB-BA deadlock.
	channelSyncLock.Unlock()
	InvalidatePricingCache()
}
