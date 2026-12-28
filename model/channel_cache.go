package model

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"slices"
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
)

var group2model2channels map[string]map[string][]int // enabled channel
var channelsIDM map[int]*Channel                     // all channels include disabled
// channel2advancedCustomConfig caches parsed Advanced Custom (type 58) configs so
// path-aware selection avoids re-parsing JSON per request. Refreshed on full sync.
var channel2advancedCustomConfig map[int]*kitdto.AdvancedCustomConfig
var channelSyncLock sync.RWMutex

// Serialize refreshes, but never hold the cache read/write lock during SQL IO.
var channelRefreshLock sync.Mutex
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
	var abilities []*Ability
	if err := DB.WithContext(ctx).Find(&abilities).Error; err != nil {
		return fmt.Errorf("load channel abilities: %w", err)
	}
	groups := make(map[string]bool)
	for _, ability := range abilities {
		groups[ability.Group] = true
	}
	newGroup2model2channels := make(map[string]map[string][]int)
	for group := range groups {
		newGroup2model2channels[group] = make(map[string][]int)
	}
	// Keep all channel records for existing tasks. Only enabled records seed
	// routing buckets; order them once rather than sorting each bucket.
	enabled := slices.DeleteFunc(channels, func(channel *Channel) bool {
		return channel.Status != common.ChannelStatusEnabled || channel.Type == constant.ChannelTypeRetiredCline
	})
	slices.SortStableFunc(enabled, func(a, b *Channel) int { return cmp.Compare(b.GetPriority(), a.GetPriority()) })
	for _, channel := range enabled {
		models := channel.GetModels()
		if len(models) == 0 {
			continue
		}
		groups := strings.SplitSeq(string(channel.Group), ",")
		for group := range groups {
			if _, ok := newGroup2model2channels[group]; !ok {
				return fmt.Errorf("channel %d references a group absent from abilities", channel.Id)
			}
			for _, model := range models {
				if _, ok := newGroup2model2channels[group][model]; !ok {
					newGroup2model2channels[group][model] = make([]int, 0)
				}
				newGroup2model2channels[group][model] = append(newGroup2model2channels[group][model], channel.Id)
			}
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
	slices.Sort(pollingIDs)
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

func GetRandomSatisfiedChannel(
	group string,
	model string,
	retry int,
	filters []dto.ChannelFilter,
) (*Channel, error) {
	retry = max(retry, 0)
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
	channels, _ := filterCandidateIDs(group2model2channels[group][model], model, filters)

	// If no channels found, try to find channels with the normalized model name.
	if len(channels) == 0 {
		normalizedModel := ratio_setting.RoutingMatchModelName(model)
		channels, _ = filterCandidateIDs(group2model2channels[group][normalizedModel], model, filters)
	}

	if len(channels) == 0 {
		return nil, nil
	}

	candidates, err := cachedPriorityBand(channels, retry)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 1 {
		return channelsIDM[candidates[0]], nil
	}
	total := 0
	for _, id := range candidates {
		w := channelsIDM[id].GetWeight()
		if w < 0 || w > math.MaxInt-total {
			return nil, errors.New("invalid channel weight total")
		}
		total += w
	}
	// Multiplying every integer weight by the same constant does not change
	// selection probabilities. Draw uniformly when no weights were provided.
	if total == 0 {
		return channelsIDM[candidates[rand.Intn(len(candidates))]], nil
	}
	ticket := rand.Intn(total)
	for _, id := range candidates {
		ch := channelsIDM[id]
		ticket -= ch.GetWeight()
		if ticket < 0 {
			return ch, nil
		}
	}
	return nil, errors.New("channel not found")
}

// cachedPriorityBand requires channelSyncLock and a non-empty candidate list.
// Retry steps through distinct priorities, clamping to the last available one.
func cachedPriorityBand(ids []int, retry int) ([]int, error) {
	sorted := true
	var previous int64
	for i, id := range ids {
		ch := channelsIDM[id]
		if ch == nil {
			return nil, fmt.Errorf("database consistency error: channel #%d does not exist, please contact the administrator", id)
		}
		priority := ch.GetPriority()
		if i > 0 && priority > previous {
			sorted = false
		}
		previous = priority
	}
	if !sorted {
		// A single cached channel may have been reprioritized since refresh.
		// Never reorder shared slices while holding a read lock.
		ids = slices.Clone(ids)
		slices.SortStableFunc(ids, func(a, b int) int { return cmp.Compare(channelsIDM[b].GetPriority(), channelsIDM[a].GetPriority()) })
	}
	start := 0
	priority := channelsIDM[ids[0]].GetPriority()
	for i := 1; i < len(ids); i++ {
		next := channelsIDM[ids[i]].GetPriority()
		if next == priority {
			continue
		}
		if retry == 0 {
			return ids[start:i], nil
		}
		start, priority = i, next
		retry--
	}
	return ids[start:], nil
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
	channelCacheRevision++
	if channel, ok := channelsIDM[id]; ok {
		channel.Status = status
	}
	if status != common.ChannelStatusEnabled {
		// delete the channel from group2model2channels
		for group, model2channels := range group2model2channels {
			for model, channels := range model2channels {
				for i, channelId := range channels {
					if channelId == id {
						// remove the channel from the slice
						group2model2channels[group][model] = append(channels[:i], channels[i+1:]...)
						break
					}
				}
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
