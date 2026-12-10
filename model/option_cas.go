package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var (
	ErrOptionChanged = errors.New("configuration changed; reload and try again")
	// ErrOptionBusy reports that another group or binding write held the
	// namespace for the whole wait; nothing was saved.
	ErrOptionBusy = errors.New("group settings are being changed; try again")
	// A private option may start to name a group as exclusive only while the
	// committed group settings give it a ratio and mark it exclusive.
	ErrGroupRatioMissing = errors.New("group has no group ratio")
	ErrGroupNotExclusive = errors.New("group is not exclusive")
)

// privateOptionNamespaceWait bounds how long a private option save waits for
// the group namespace. Requests need requestPolicyOptionMutex to apply newer
// group settings, so the save must not hold it behind a long or stuck
// namespace holder without limit.
var privateOptionNamespaceWait = 5 * time.Second

// CompareAndSwapPrivateOption commits a module-owned, opaque secret option
// only while its original value is unchanged. A nil expected value means the
// record must not exist. This protects rotations and read/modify/write updates
// across processes without introducing another configuration store.
//
// exclusiveGroups are the groups next starts to treat as exclusive. They are
// checked against the committed group settings under the namespace lock, so a
// concurrent rename or catalog change cannot slip between check and commit.
//
// The Secret suffix is required because the generic options API filters these
// records. Typed host settings must use their own specialized update path.
func CompareAndSwapPrivateOption(ctx context.Context, key string, expected *string, next string, exclusiveGroups ...string) error {
	if !strings.HasSuffix(key, "Secret") {
		return errors.New("private option keys must end in Secret")
	}
	if err := validateOptionValue(key, next); err != nil {
		return err
	}
	// The option reload reads and applies its snapshot under this mutex. Holding
	// it from commit through publication keeps local publications in commit
	// order and stops a reload that read before this commit from publishing its
	// older value afterwards. The conditional SQL operation provides the
	// cross-node compare-and-swap fence.
	requestPolicyOptionMutex.Lock()
	defer requestPolicyOptionMutex.Unlock()
	db := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
	err := db.Transaction(func(tx *gorm.DB) error {
		// InsertBound holds this lock through binding commit. A disabling
		// save therefore sees every earlier issuance in its revocation scan,
		// including the first save when there is no option row to lock.
		waitCtx, cancel := context.WithTimeout(ctx, privateOptionNamespaceWait)
		err := lockGroupNamespace(tx.WithContext(waitCtx))
		waitedOut := err != nil && waitCtx.Err() != nil && ctx.Err() == nil
		cancel()
		if waitedOut {
			return ErrOptionBusy
		}
		if err != nil {
			return err
		}
		if len(exclusiveGroups) > 0 {
			ratios, err := groupRatioKeysTx(tx)
			if err != nil {
				common.SysError(common.LogText("private option group ratio check failed: %s", common.MaskSensitiveLogInfo(err.Error())))
				return errors.New("failed to save private configuration")
			}
			catalog, err := readGroupCatalogTx(tx)
			if err != nil {
				common.SysError(common.LogText("private option group catalog check failed: %s", common.MaskSensitiveLogInfo(err.Error())))
				return errors.New("failed to save private configuration")
			}
			for _, group := range exclusiveGroups {
				if _, configured := ratios[group]; !configured {
					return ErrGroupRatioMissing
				}
				if !catalog[group].Exclusive {
					return ErrGroupNotExclusive
				}
			}
		}
		var result *gorm.DB
		if expected == nil {
			result = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: key, Value: next})
		} else {
			result = tx.Model(&Option{}).Where("key = ? AND value = ?", key, *expected).Update("value", next)
		}
		if result.Error != nil {
			return errors.New("failed to save private configuration")
		}
		if result.RowsAffected != 1 {
			return ErrOptionChanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := updateOptionMap(key, next); err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return nil
}
