package model

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Fixed reasons the host records when it disables a task plugin channel, or
// one of its keys, for a credential only a login can restore. A successful
// login re-enables what was disabled for one of them; a manual disable stays.
const (
	ChannelStatusReasonPluginLoginRequired = "Plugin credential login required"
	ChannelStatusReasonPluginNeedsLogin    = "Plugin credential needs a new login"
)

// ErrChannelKeyChanged reports a channel key that changed while a locked
// update waited, which only a write outside UpdateChannelLocked can do.
var ErrChannelKeyChanged = errors.New("channel key changed during the credential update")

// SQLite serves one node, so process locks stand in for its row locks.
var (
	sqliteChannelKeyLocks sync.Map // channel id -> *sync.Mutex
	sqlitePluginLoginLock sync.Mutex
)

func sqliteChannelKeyLock(channelID int) *sync.Mutex {
	lock, _ := sqliteChannelKeyLocks.LoadOrStore(channelID, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// channelChanges compares only columns editable by a credential operation.
// Snapshot channel_info before the callback, since it can edit maps in place.
func channelChanges(channel *Channel, update func(*Channel) error) (map[string]any, error) {
	key, status, other := channel.Key, channel.Status, channel.OtherInfo
	before, err := common.Marshal(channel.ChannelInfo)
	if err != nil {
		return nil, err
	}
	if err := update(channel); err != nil {
		return nil, err
	}
	channel.Keys = nil
	after, err := common.Marshal(channel.ChannelInfo)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if channel.Key != key {
		fields["key"] = channel.Key
	}
	if channel.Status != status {
		fields["status"] = channel.Status
	}
	if channel.OtherInfo != other {
		fields["other_info"] = channel.OtherInfo
	}
	if !bytes.Equal(before, after) {
		fields["channel_info"] = channel.ChannelInfo
	}
	return fields, nil
}

// The caller owns the transaction. The optional old key guards SQLite
// against a writer outside the process lock during the callback.
func writeChannelChanges(tx *gorm.DB, channelID int, fields map[string]any, oldKey *string) error {
	if len(fields) == 0 {
		return nil
	}
	q := tx.Model(&Channel{}).Where("id = ?", channelID)
	if oldKey != nil {
		q = q.Where(map[string]any{"key": *oldKey})
	}
	result := q.Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if oldKey != nil && result.RowsAffected != 1 {
		return ErrChannelKeyChanged
	}
	if status, ok := fields["status"]; ok {
		return tx.Model(&Ability{}).Where("channel_id = ?", channelID).Select("enabled").Update("enabled", status == common.ChannelStatusEnabled).Error
	}
	return nil
}

// UpdateChannelLocked lets update change a channel's key while no other node
// or goroutine can: MySQL and PostgreSQL hold the channel row lock across
// update, and SQLite holds a process lock. update must not wait on the
// network, because every request of a multi-key channel waits on this lock.
// Every write of a channel's key goes through here or through
// UpdateTaskPluginChannelLocked or Channel.UpdateWithKey, which take the same
// locks; Channel.Update keeps it. The update reads the stored key, never a copy
// a refresh has replaced since.
// update receives the stored channel and may change its Key, Status,
// OtherInfo and ChannelInfo; the changed ones are written together. The
// stored channel afterwards is returned, a new key is published to this
// node's channel cache, and a new status to the channel's abilities.
func UpdateChannelLocked(channelID int, update func(channel *Channel) error) (*Channel, error) {
	var channel Channel
	var fields map[string]any
	var err error
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(channelID)
		lock.Lock()
		defer lock.Unlock()
		if err := DB.First(&channel, "id = ?", channelID).Error; err != nil {
			return nil, err
		}
		key := channel.Key
		fields, err = channelChanges(&channel, update)
		if err == nil && len(fields) > 0 {
			err = DB.Transaction(func(tx *gorm.DB) error { return writeChannelChanges(tx, channelID, fields, &key) })
		}
	} else {
		err = DB.Transaction(func(tx *gorm.DB) error {
			if err := lockForUpdate(tx).First(&channel, "id = ?", channelID).Error; err != nil {
				return err
			}
			var err error
			fields, err = channelChanges(&channel, update)
			if err != nil {
				return err
			}
			return writeChannelChanges(tx, channelID, fields, nil)
		})
	}
	if err != nil {
		return nil, err
	}
	if len(fields) > 0 {
		if _, ok := fields["key"]; ok {
			CacheUpdateChannelKey(channelID, channel.Key)
		}
		BumpSyncTopic(SyncTopicChannels)
	}
	return &channel, nil
}

// UpdateTaskPluginChannelLocked runs update on a task plugin channel while
// every other task plugin channel is locked too, so a check across channels,
// such as one account per plugin, cannot interleave with another login's
// write. update may change Key, Status, OtherInfo and ChannelInfo and must not
// wait on the network. The caller reloads the channel cache.
func UpdateTaskPluginChannelLocked(channelID int, update func(channel *Channel, others []*Channel) error) error {
	// Key status and the polling cursor share channel_info; see UpdateChannelStatus.
	pollingLock := GetChannelPollingLock(channelID)
	pollingLock.Lock()
	defer pollingLock.Unlock()
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		sqlitePluginLoginLock.Lock()
		defer sqlitePluginLoginLock.Unlock()
		keyLock := sqliteChannelKeyLock(channelID)
		keyLock.Lock()
		defer keyLock.Unlock()
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var channels []*Channel
		if err := lockForUpdate(tx).Where("type = ?", constant.ChannelTypeTaskPlugin).Order("id").Find(&channels).Error; err != nil {
			return err
		}
		var target *Channel
		others := make([]*Channel, 0, len(channels))
		for _, channel := range channels {
			if channel.Id == channelID {
				target = channel
				continue
			}
			others = append(others, channel)
		}
		if target == nil {
			return gorm.ErrRecordNotFound
		}
		fields, err := channelChanges(target, func(ch *Channel) error { return update(ch, others) })
		if err != nil {
			return err
		}
		return writeChannelChanges(tx, channelID, fields, nil)
	})
	if err == nil {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}

// CacheUpdateChannelKey publishes a new key for a cached channel. The cached
// channel is replaced by a copy, so a request holding the previous one keeps
// reading a consistent key.
func CacheUpdateChannelKey(id int, key string) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	cached, ok := channelsIDM[id]
	if !ok {
		return
	}
	updated := *cached
	updated.Key = key
	updated.Keys = nil
	updated.Keys = updated.GetKeys()
	channelsIDM[id] = &updated
	// A refresh may already have read the previous row. Weight tables contain
	// IDs only and keep resolving the channel from the current snapshot.
	channelCacheRevision++
}

// channelRelayConfig returns the relay routes of a task plugin channel's
// plugin, nil for any other channel. It reads the setting without GetSetting,
// which clears the stored setting when it is invalid, so a pricing read never
// writes the channel.
func channelRelayConfig(ch *Channel) *dto.AdvancedCustomConfig {
	var setting dto.ChannelSettings
	if ch.Type != constant.ChannelTypeTaskPlugin || ch.Setting == nil || common.UnmarshalJsonStr(*ch.Setting, &setting) != nil {
		return nil
	}
	plugin, ok := jsplugin.DefaultRegistry.Get(setting.TaskPluginKey)
	if !ok {
		return nil
	}
	return plugin.Meta.RelayConfig()
}

// UpdateScheduledChannelLocked persists a completed scheduled result. update
// only compares the prepared key and applies validated data to the current row;
// it must not run JavaScript or perform network I/O. The polling/key locks and
// database transaction therefore cover only the short persistence step.
func UpdateScheduledChannelLocked(ctx context.Context, channelID int, update func(channel *Channel) error) (*Channel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pollingLock := GetChannelPollingLock(channelID)
	pollingLock.Lock()
	defer pollingLock.Unlock()
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		keyLock := sqliteChannelKeyLock(channelID)
		keyLock.Lock()
		defer keyLock.Unlock()
	}
	var channel Channel
	var fields map[string]any
	// Failed SQL must not include a credential, including in debug mode.
	db := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", channelID).First(&channel).Error; err != nil {
			return err
		}
		var err error
		fields, err = channelChanges(&channel, update)
		if err != nil {
			return err
		}
		return writeChannelChanges(tx, channelID, fields, nil)
	})
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return &channel, nil
	}
	defer BumpSyncTopic(SyncTopicChannels)
	if _, ok := fields["key"]; ok {
		CacheUpdateChannelKey(channelID, channel.Key)
	}
	if common.MemoryCacheEnabled && (fields["status"] != nil || fields["channel_info"] != nil || fields["other_info"] != nil) {
		channelSyncLock.Lock()
		if cached, ok := channelsIDM[channelID]; ok {
			updated := *cached
			updated.Key, updated.Keys = channel.Key, nil
			updated.ChannelInfo = channel.ChannelInfo
			updated.ChannelInfo.MultiKeyPollingIndex = cached.ChannelInfo.MultiKeyPollingIndex
			updated.OtherInfo = channel.OtherInfo
			updated.Keys = updated.GetKeys()
			channelsIDM[channelID] = &updated
		}
		setCachedChannelStatusLocked(channelID, channel.Status)
		if channel.Status == common.ChannelStatusEnabled {
			// The existing cache status path removes disabled channels. Restore
			// this scheduled result to selection immediately when it enables one.
			if cached, ok := channelsIDM[channelID]; ok {
				if group2model2channels == nil {
					group2model2channels = make(map[string]map[string][]int)
				}
				for group := range strings.SplitSeq(string(cached.Group), ",") {
					if group2model2channels[group] == nil {
						group2model2channels[group] = make(map[string][]int)
					}
					for _, model := range cached.GetModels() {
						ids := group2model2channels[group][model]
						if slices.Contains(ids, channelID) {
							continue
						}
						group2model2channels[group][model] = append(ids, channelID)
					}
				}
			}
		}
		channelSyncLock.Unlock()
	}
	return &channel, nil
}

// SetScheduledChannelKeyStatus applies an automatic status transition to the
// stored key. Call it only inside UpdateScheduledChannelLocked, after locating
// the key again; a manual disable can never be undone by a plugin.
func SetScheduledChannelKeyStatus(channel *Channel, keyIndex, status int, reason string) bool {
	if channel.Status != common.ChannelStatusEnabled && channel.Status != common.ChannelStatusAutoDisabled {
		return false
	}
	channel.Keys = nil
	keys := []string{channel.Key}
	if channel.ChannelInfo.IsMultiKey {
		keys = channel.GetKeys()
	}
	if keyIndex < 0 || keyIndex >= len(keys) {
		return false
	}
	current := channel.Status
	if channel.ChannelInfo.IsMultiKey {
		current = common.ChannelStatusEnabled
		if stored, ok := channel.ChannelInfo.MultiKeyStatusList[keyIndex]; ok {
			current = stored
		}
	} else if keyIndex != 0 {
		return false
	}
	switch status {
	case common.ChannelStatusEnabled:
		if current != common.ChannelStatusAutoDisabled {
			return false
		}
	case common.ChannelStatusAutoDisabled:
		if current != common.ChannelStatusEnabled || !channel.GetAutoBan() {
			return false
		}
	default:
		return false
	}
	if channel.ChannelInfo.IsMultiKey {
		handlerMultiKeyUpdate(channel, keys[keyIndex], status, reason)
		if status == common.ChannelStatusEnabled {
			delete(channel.ChannelInfo.MultiKeyDisabledReason, keyIndex)
			delete(channel.ChannelInfo.MultiKeyDisabledTime, keyIndex)
		}
	} else {
		channel.Status = status
		channel.SetStatusReason(reason)
	}
	return true
}
