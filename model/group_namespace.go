package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	groupConfigVersionOptionKey = "GroupConfigVersion"
	groupRenameAliasesOptionKey = "GroupRenameAliases"
	groupConfigRedisChannel     = "new-api:group-config:invalidate"

	// Stable application-scoped PostgreSQL advisory lock id ("GRPNAME").
	groupNamespaceAdvisoryLockID int64 = 0x4752504e414d45
)

var (
	ErrGroupReferenceRenamed = errors.New("group reference was renamed")

	groupConfigAppliedVersion     atomic.Int64
	groupConfigVersionInitialized atomic.Bool
	groupConfigRuntimeInvalid     atomic.Bool
	groupConfigApplyMutex         sync.Mutex
	groupConfigSubscriberOnce     sync.Once
)

type groupConfigInvalidationEvent struct {
	Version  int64                `json:"version"`
	Mappings []GroupRenameMapping `json:"mappings,omitempty"`
}

func groupNamespaceMetadataAvailable(tx *gorm.DB) bool {
	if tx == nil {
		return false
	}
	// Focused SQLite unit fixtures may intentionally migrate only the model
	// under test. Production schemas always contain options. Skip namespace
	// metadata only for those incomplete SQLite fixtures; PostgreSQL/MySQL stay
	// fail-closed.
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx.Migrator().HasTable(&Option{})
	}
	return true
}

// lockGroupNamespace serializes every write that can change a group reference.
// PostgreSQL uses a transaction-scoped advisory lock so inserts and updates
// serialize even when no row exists yet. MySQL falls back to a locked option
// row; SQLite keeps its existing single-writer transaction behavior.
func lockGroupNamespace(tx *gorm.DB) error {
	if tx == nil {
		return errors.New("group namespace lock requires a transaction")
	}
	if !groupNamespaceMetadataAvailable(tx) {
		return nil
	}
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return tx.Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error
	}

	option := Option{Key: groupConfigVersionOptionKey, Value: "0"}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoNothing: true,
	}).Create(&option).Error; err != nil {
		return err
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	return lockForUpdate(tx).Where(&Option{Key: groupConfigVersionOptionKey}).First(&option).Error
}

func loadGroupRenameAliasesTx(tx *gorm.DB) (map[string]string, error) {
	if tx == nil {
		tx = DB
	}
	var option Option
	query := tx.Where(&Option{Key: groupRenameAliasesOptionKey}).Limit(1).Find(&option)
	if query.Error != nil {
		return nil, query.Error
	}
	if query.RowsAffected == 0 || strings.TrimSpace(option.Value) == "" {
		return map[string]string{}, nil
	}
	aliases := make(map[string]string)
	if err := common.UnmarshalJsonStr(option.Value, &aliases); err != nil {
		return nil, fmt.Errorf("invalid %s option: %w", groupRenameAliasesOptionKey, err)
	}
	return aliases, nil
}

func loadConfiguredGroupNamesTx(tx *gorm.DB) (map[string]struct{}, error) {
	values := make(map[string]string, len(groupRenameOptionKeys))
	var options []Option
	if err := tx.Where(map[string]any{"key": groupRenameOptionKeys}).Find(&options).Error; err != nil {
		return nil, err
	}
	for _, option := range options {
		values[option.Key] = option.Value
	}
	if err := validateGroupOptionAliases(values, nil); err != nil {
		return nil, err
	}
	// Compare only real persisted definitions. A dotted-only row wins over
	// stale runtime defaults (and their potentially rounded numeric literals).
	for alias, canonical := range groupOptionAliases {
		if raw, ok := values[alias]; ok {
			if _, exists := values[canonical]; !exists {
				values[canonical] = raw
			}
		}
	}
	for _, key := range groupRenameOptionKeys {
		if _, exists := values[key]; !exists && canonicalGroupOptionKey(key) == key {
			values[key] = groupRenameMemoryOptionValue(key)
		}
	}
	// Policy membership is a reference, not a definition or authorization to
	// reintroduce a renamed group into subscriptions or other group writers.
	delete(values, setting.SensitiveCheckExemptGroupsOptionKey)
	delete(values, request_plugin_setting.InstancesOption)
	configured := make(map[string]struct{})
	if err := collectGroupNamesFromOptions(values, configured); err != nil {
		return nil, err
	}
	return configured, nil
}

// validateGroupNamesForWriteTx runs only after lockGroupNamespace. A source key
// from a committed rename is rejected unless an administrator explicitly
// reintroduced that key into current group settings.
func validateGroupNamesForWriteTx(tx *gorm.DB, groups ...string) error {
	if !groupNamespaceMetadataAvailable(tx) {
		return nil
	}
	aliases, err := loadGroupRenameAliasesTx(tx)
	if err != nil || len(aliases) == 0 {
		return err
	}
	configured, err := loadConfiguredGroupNamesTx(tx)
	if err != nil {
		return err
	}
	for _, raw := range groups {
		group := strings.TrimSpace(raw)
		if group == "" {
			continue
		}
		target, renamed := aliases[group]
		if !renamed {
			continue
		}
		if _, reintroduced := configured[group]; reintroduced {
			continue
		}
		return fmt.Errorf("%w: %s -> %s; reload and retry", ErrGroupReferenceRenamed, group, target)
	}
	return nil
}

// validateConfiguredGroupNamesForWriteTx validates the values that a writer
// will actually persist. This is stricter than the alias check used by legacy
// writers: a group must still be present in the committed group options.
func validateConfiguredGroupNamesForWriteTx(tx *gorm.DB, groups ...string) error {
	if err := validateGroupNamesForWriteTx(tx, groups...); err != nil {
		return err
	}
	configured, err := loadConfiguredGroupNamesTx(tx)
	if err != nil {
		return err
	}
	for _, raw := range groups {
		group := strings.TrimSpace(raw)
		if group == "" {
			continue
		}
		if _, ok := configured[group]; !ok {
			return fmt.Errorf("group %q is not configured", group)
		}
	}
	return nil
}

func validateJoinedGroupsForWriteTx(tx *gorm.DB, joined string) error {
	if strings.TrimSpace(joined) == "" {
		return nil
	}
	groups := make([]string, 0)
	for group := range strings.SplitSeq(strings.Trim(joined, ","), ",") {
		if trimmed := strings.TrimSpace(group); trimmed != "" {
			groups = append(groups, trimmed)
		}
	}
	return validateGroupNamesForWriteTx(tx, groups...)
}

func validateTokenGroupsForWriteTx(tx *gorm.DB, token *Token) error {
	if token == nil {
		return nil
	}
	groups := []string{token.Group}
	if strings.TrimSpace(token.AutoGroups) != "" {
		var autoGroups []string
		if err := common.UnmarshalJsonStr(token.AutoGroups, &autoGroups); err != nil {
			return fmt.Errorf("%w: token auto_groups", ErrGroupRenameInvalidAutoGroups)
		}
		groups = append(groups, autoGroups...)
	}
	// Smart routing never uses the retained manual scope. Keep a parseable
	// draft editable even after an old group has been renamed or removed.
	if token.SmartRouting {
		return nil
	}
	return validateGroupNamesForWriteTx(tx, groups...)
}

func recordGroupRenameAliasesTx(tx *gorm.DB, mappings []GroupRenameMapping) error {
	if len(mappings) == 0 {
		return nil
	}
	aliases, err := loadGroupRenameAliasesTx(tx)
	if err != nil {
		return err
	}
	for _, mapping := range mappings {
		for source, target := range aliases {
			if target == mapping.From {
				aliases[source] = mapping.To
			}
		}
		aliases[mapping.From] = mapping.To
	}
	data, err := common.Marshal(aliases)
	if err != nil {
		return err
	}
	option := Option{Key: groupRenameAliasesOptionKey, Value: string(data)}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&option).Error
}

func bumpGroupConfigVersionTx(tx *gorm.DB) (int64, error) {
	return advanceGroupConfigVersionTx(tx, nil)
}

func advanceGroupConfigVersionTx(tx *gorm.DB, change *marketTransition) (int64, error) {
	option := Option{Key: groupConfigVersionOptionKey, Value: "0"}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoNothing: true,
	}).Create(&option).Error; err != nil {
		return 0, err
	}
	if err := lockForUpdate(tx).Where(&Option{Key: groupConfigVersionOptionKey}).First(&option).Error; err != nil {
		return 0, err
	}
	current, err := strconv.ParseInt(strings.TrimSpace(option.Value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid group config version %q: %w", option.Value, err)
	}
	next := current + 1
	if err := tx.Model(&Option{}).Where(&Option{Key: groupConfigVersionOptionKey}).
		Update("value", strconv.FormatInt(next, 10)).Error; err != nil {
		return 0, err
	}
	// A savepoint isolates optional presentation storage failures. On failure
	// the cursor stays behind the durable namespace revision, so old data cannot
	// appear current. Never abort a valid ACL or price update for a badge.
	if err := tx.Transaction(func(sidecar *gorm.DB) error {
		return recordMarketRevisionTx(sidecar, current, next, change)
	}); err != nil {
		common.SysError("marketplace activity recording unavailable; notices suppressed")
	}
	if change != nil {
		if err := retireChangedPublicModelLinesTx(tx, change); err != nil {
			return 0, err
		}
	}
	return next, nil
}

func updateUserGroupTx(tx *gorm.DB, userID int, group string) error {
	if err := lockGroupNamespace(tx); err != nil {
		return err
	}
	if err := validateGroupNamesForWriteTx(tx, group); err != nil {
		return err
	}
	if err := requireBillingLaneV1UserDeletionDrainedTx(tx, userID); err != nil {
		return err
	}
	if err := advanceUserPermissionRevisionTx(tx, userID); err != nil {
		return err
	}
	return tx.Model(&User{}).Where("id = ?", userID).Update("group", group).Error
}

func groupConfigTopic(database int) string {
	return fmt.Sprintf("%s:db:%d", groupConfigRedisChannel, database)
}

func PublishGroupConfigInvalidation(version int64, mappings []GroupRenameMapping) error {
	if version <= 0 || !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	payload, err := common.Marshal(groupConfigInvalidationEvent{Version: version, Mappings: mappings})
	if err != nil {
		return err
	}
	return common.RDB.Publish(context.Background(), groupConfigTopic(common.RDB.Options().DB), payload).Err()
}

func StartGroupConfigSubscriber(ctx context.Context) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	groupConfigSubscriberOnce.Do(func() { go RunGroupConfigSubscriber(ctx) })
}

// RunGroupConfigSubscriber blocks until cancellation so the composition root
// can join the subscriber before closing Redis or the SQL connection pools.
func RunGroupConfigSubscriber(ctx context.Context) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pubsub := common.RDB.Subscribe(ctx, groupConfigTopic(common.RDB.Options().DB))
	defer pubsub.Close()
	receiveGroupConfigEvents(ctx, pubsub.Channel())
}

func receiveGroupConfigEvents(ctx context.Context, ch <-chan *redis.Message) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			var event groupConfigInvalidationEvent
			if err := common.Unmarshal([]byte(msg.Payload), &event); err != nil {
				common.SysLog("failed to decode group config invalidation: " + err.Error())
				continue
			}
			if err := reconcileGroupConfigNotification(ctx, event, readGroupConfigVersion, applyGroupConfigInvalidation); err != nil {
				common.SysLog("failed to apply group config invalidation: " + common.MaskSensitiveLogInfo(err.Error()))
			}
		}
	}
}

// Pub/Sub is only an invalidation hint, not a committed generation. If the
// primary has moved on, the notification cannot describe what its snapshot
// changed; let the existing cache rebuild path reconcile the full snapshot.
func reconcileGroupConfigNotification(ctx context.Context, event groupConfigInvalidationEvent, readVersion func(context.Context) (int64, error), apply func(int64, []GroupRenameMapping, bool) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if event.Version <= 0 {
		return ErrGroupConfigChanged
	}
	version, err := readVersion(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if version != event.Version {
		event.Mappings = nil
	}
	// Mapping hints are sent by the existing internal publisher. Checking the
	// primary confirms the generation, not authenticity of those map values.
	return apply(version, event.Mappings, true)
}

func reloadGroupRuntimeOptions() error {
	// The caller owns requestPolicyOptionMutex before groupConfigApplyMutex.
	groupRenameRuntimeApplyMutex.Lock()
	defer groupRenameRuntimeApplyMutex.Unlock()
	keys := []string{groupMarketDataKey, groupMarketCursorKey, groupRateLimitBucketsOptionKey, groupCatalogOptionKey, groupCatalogIconsOptionKey, groupCatalogBadgesOptionKey, request_plugin_setting.InstancesOption}
	for key := range groupRenameWritableOptionKeys {
		keys = append(keys, key)
	}
	var options []Option
	if err := DB.Where(map[string]any{"key": keys}).Find(&options).Error; err != nil {
		return err
	}
	values := make(map[string]string, len(options))
	for _, option := range options {
		values[option.Key] = option.Value
	}
	if err := validateGroupOptionAliases(values, nil); err != nil {
		return err
	}
	if err := validateGroupRuntimeValues(values); err != nil {
		return err
	}
	loadMarketRuntime(values)
	buckets, err := parseGroupRateLimitBuckets(values[groupRateLimitBucketsOptionKey])
	if err != nil {
		return err
	}
	groupRateLimitBuckets.Store(&buckets)
	if err := loadGroupCatalogRuntime(values[groupCatalogOptionKey], values[groupCatalogIconsOptionKey], values[groupCatalogBadgesOptionKey]); err != nil {
		return err
	}
	if err := publishGroupRatioRuntime(values); err != nil {
		return err
	}
	for _, option := range options {
		if groupRatioRuntimeField(option.Key) != "" {
			continue
		}
		if isGroupMarketOption(option.Key) || option.Key == groupRateLimitBucketsOptionKey || isGroupCatalogOption(option.Key) {
			continue
		}
		if err := updateOptionMap(option.Key, option.Value); err != nil {
			return err
		}
	}
	return refreshRequestPolicySnapshot()
}

func applyGroupConfigInvalidation(version int64, mappings []GroupRenameMapping, reloadOptions bool) error {
	return applyGroupConfigInvalidationWithRefresh(version, mappings, reloadOptions, false, reloadGroupRuntimeOptions, refreshGroupRuntimeCaches)
}

// Only the node that just committed group settings may announce another sync
// topic. Subscribers and admission/periodic retries use the cache-only path.
func applyCommittedGroupConfigInvalidation(version int64, mappings []GroupRenameMapping) error {
	return applyGroupConfigInvalidationWithRefresh(version, mappings, true, true, reloadGroupRuntimeOptions, refreshGroupRuntimeCaches)
}

func applyGroupConfigInvalidationWithRefresh(version int64, mappings []GroupRenameMapping, reloadOptions, committedHere bool, reload func() error, refresh func([]GroupRenameMapping, bool, bool) error) error {
	if version < 0 {
		return ErrGroupConfigChanged
	}
	if version < groupConfigAppliedVersion.Load() || (version == groupConfigAppliedVersion.Load() && groupConfigVersionInitialized.Load() && !groupConfigRuntimeInvalid.Load()) {
		return nil
	}
	if reloadOptions {
		// Periodic option loads already own the policy mutex and pass false.
		// Keep the same lock order for Pub/Sub to avoid an inversion with them.
		requestPolicyOptionMutex.Lock()
		defer requestPolicyOptionMutex.Unlock()
	}
	if reloadOptions {
		groupConfigRuntimeMutex.Lock()
		defer groupConfigRuntimeMutex.Unlock()
	}
	groupConfigApplyMutex.Lock()
	defer groupConfigApplyMutex.Unlock()
	current, initialized, invalid := groupConfigAppliedVersion.Load(), groupConfigVersionInitialized.Load(), groupConfigRuntimeInvalid.Load()
	if version < current || (version == current && initialized && !invalid) {
		return nil
	}
	// Mappings cover one committed notification, not every missed event or
	// a partial earlier refresh. Only use them from a known good predecessor.
	fullRefresh := !canApplyTargetedGroupRefresh(version, current, initialized, invalid, len(mappings))
	// Only the committing node knows that an empty mapping really was an
	// options/catalog-only edit. Never infer this from a notification or poll.
	if committedHere && len(mappings) == 0 && initialized && !invalid && version == current+1 {
		fullRefresh = false
	}
	groupConfigRuntimeInvalid.Store(true)
	if reloadOptions {
		if err := reload(); err != nil {
			return err
		}
	}
	if err := refresh(mappings, fullRefresh, committedHere); err != nil {
		return err
	}
	groupConfigAppliedVersion.Store(version)
	groupConfigVersionInitialized.Store(true)
	groupConfigRuntimeInvalid.Store(false)
	return nil
}

func canApplyTargetedGroupRefresh(version, current int64, initialized, invalid bool, mappingCount int) bool {
	return initialized && !invalid && mappingCount > 0 && version > 0 && current == version-1
}

func setGroupConfigAppliedVersion(version int64) {
	groupConfigVersionInitialized.Store(true)
	for version > 0 {
		current := groupConfigAppliedVersion.Load()
		if version <= current || groupConfigAppliedVersion.CompareAndSwap(current, version) {
			return
		}
	}
}

// syncGroupConfigVersionAfterOptionLoad is the periodic-sync fallback for
// missed Pub/Sub events. The options have already been loaded into runtime, so
// only dependent caches need rebuilding.
func syncGroupConfigVersionAfterOptionLoad(options []*Option) {
	var version int64
	for _, option := range options {
		if option == nil || option.Key != groupConfigVersionOptionKey {
			continue
		}
		parsed, err := strconv.ParseInt(strings.TrimSpace(option.Value), 10, 64)
		if err != nil || parsed < 0 {
			groupConfigRuntimeInvalid.Store(true)
			return
		}
		version = parsed
		break
	}

	// Mark even version zero as an initialized runtime snapshot. A node may
	// start before the first rename creates GroupConfigVersion; if it then
	// misses that first Pub/Sub event, the later 0 -> 1 periodic observation
	// must rebuild dependent caches instead of being mistaken for first init.
	if !groupConfigVersionInitialized.Load() && !groupConfigRuntimeInvalid.Load() {
		groupConfigAppliedVersion.Store(version)
		groupConfigVersionInitialized.Store(true)
		return
	}

	current := groupConfigAppliedVersion.Load()
	if version < current {
		groupConfigRuntimeInvalid.Store(true)
		return
	}
	if version > current || groupConfigRuntimeInvalid.Load() {
		if err := applyGroupConfigInvalidation(version, nil, false); err != nil {
			common.SysLog("failed to recover group config after periodic option sync: " + err.Error())
		}
	}
}

func refreshGroupRuntimeCaches(mappings []GroupRenameMapping, full, notifyPlanPeers bool) error {
	InvalidatePricingCache()
	if err := RefreshChannelCache(context.Background()); err != nil {
		return err // Do not acknowledge an invalidation whose snapshot was not applied.
	}

	if !full && len(mappings) == 0 {
		return nil // No user, token or subscription references changed.
	}
	var targets []string
	var planIDs []int
	if full {
		if err := DB.Model(&SubscriptionPlan{}).Pluck("id", &planIDs).Error; err != nil {
			return err
		}
	} else {
		for _, mapping := range mappings {
			targets = append(targets, mapping.To)
		}
		if err := DB.Model(&SubscriptionPlan{}).
			Where("upgrade_group IN ? OR downgrade_group IN ?", targets, targets).
			Pluck("id", &planIDs).Error; err != nil {
			return err
		}
	}

	planIDs = compactSortedInts(planIDs)
	if len(planIDs) != 0 {
		// All paths that acknowledge a refreshed version must first prove cache
		// invalidation succeeded. The ordinary plan writer helper cannot be
		// used here: it ignores cache errors and announces a task per plan.
		cache := getSubscriptionPlanCache()
		for batch := range slices.Chunk(planIDs, 256) {
			keys := make([]string, len(batch))
			for i, planID := range batch {
				keys[i] = subscriptionPlanCacheKey(planID)
			}
			if _, err := cache.DeleteMany(keys); err != nil {
				return err
			}
		}
		if err := getSubscriptionPlanInfoCache().Purge(); err != nil {
			return err
		}
	}
	if err := reconcileGroupPermissionCaches(targets); err != nil {
		return err
	}
	if notifyPlanPeers && len(planIDs) != 0 {
		// A single full plan-topic reload serves every affected plan. Only the
		// originating mutation emits this notice; retries create no DB tasks.
		BumpSyncTopic(SyncTopicSubscriptionPlans)
	}
	return nil
}

func compactSortedInts(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	sort.Ints(values)
	return slices.Compact(values)
}

// Rename transactions already fence each changed identity before updating it.
// Reconcile missed invalidations in batches. Only revoke stale floors here:
// clearing pending claims or publishing permissions requires a locked DB read.
// Cold readers do that on demand, preserving live quota counters.
func reconcileGroupPermissionCaches(targets []string) error {
	if !common.RedisEnabled {
		return nil
	}
	users := DB.Model(&User{}).Select("id", "cache_revision")
	tokens := DB.Model(&Token{}).Select("id", "key", "cache_revision")
	if len(targets) != 0 {
		subscriptions := DB.Model(&UserSubscription{}).Select("user_id").Where("status = ?", groupRenameActiveStatus).
			Where("upgrade_group IN ? OR prev_user_group IN ? OR downgrade_group IN ?", targets, targets, targets)
		users = users.Where("("+commonGroupCol+" IN ? OR id IN (?))", targets, subscriptions)
		tokens = tokens.Where("("+commonGroupCol+" IN ? OR auto_groups <> '')", targets)
	}

	const batchSize = 256
	var userBatch []User
	err := users.FindInBatches(&userBatch, batchSize, func(_ *gorm.DB, _ int) error {
		if !common.RedisEnabled {
			return nil
		}
		revisions := make(map[string]int64, len(userBatch))
		for _, user := range userBatch {
			_, key := userPermissionKeys(user.Id)
			revisions[key] = user.CacheRevision
		}
		return revokeStaleGroupRevisions(revisions)
	}).Error
	if err != nil {
		return err
	}
	var tokenBatch []Token
	return tokens.FindInBatches(&tokenBatch, batchSize, func(_ *gorm.DB, _ int) error {
		if !common.RedisEnabled {
			return nil
		}
		revisions := make(map[string]int64, len(tokenBatch))
		for _, token := range tokenBatch {
			_, key := tokenPermissionKeys(token.Key)
			revisions[key] = token.CacheRevision
		}
		return revokeStaleGroupRevisions(revisions)
	}).Error
}

func revokeStaleGroupRevisions(revisions map[string]int64) error {
	const script = `
local current = redis.call('GET', KEYS[1])
if current and tonumber(current) < tonumber(ARGV[1]) then
  return redis.call('DEL', KEYS[1])
end
return 0`
	ctx, cancel := context.WithTimeout(context.Background(), permissionCacheTimeout)
	defer cancel()
	pipe := common.RDB.Pipeline()
	for key, revision := range revisions {
		if revision < 1 || revision > maxPermissionRevision {
			return ErrPermissionCacheStale
		}
		pipe.Eval(ctx, script, []string{key}, revision)
	}
	_, err := pipe.Exec(ctx)
	return err
}
