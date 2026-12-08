package model

import (
	"context"
	"errors"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var ErrOptionChanged = errors.New("configuration changed; reload and try again")
var privateOptionCASMu sync.Mutex

// CompareAndSwapPrivateOption commits a module-owned, opaque secret option
// only while its original value is unchanged. A nil expected value means the
// record must not exist. This protects rotations and read/modify/write updates
// across processes without introducing another configuration store.
//
// The Secret suffix is required because the generic options API filters these
// records. Typed host settings must use their own specialized update path.
func CompareAndSwapPrivateOption(ctx context.Context, key string, expected *string, next string) error {
	if !strings.HasSuffix(key, "Secret") {
		return errors.New("private option keys must end in Secret")
	}
	if err := validateOptionValue(key, next); err != nil {
		return err
	}
	// Keep local writers' cache publication in commit order. The conditional
	// SQL operation provides the cross-node compare-and-swap fence.
	privateOptionCASMu.Lock()
	defer privateOptionCASMu.Unlock()
	db := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
	var result *gorm.DB
	if expected == nil {
		result = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: key, Value: next})
	} else {
		result = db.Model(&Option{}).Where("key = ? AND value = ?", key, *expected).Update("value", next)
	}
	if result.Error != nil {
		return errors.New("failed to save private configuration")
	}
	if result.RowsAffected != 1 {
		return ErrOptionChanged
	}
	if err := updateOptionMap(key, next); err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return nil
}
