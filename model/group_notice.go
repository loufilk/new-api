package model

import (
	"context"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const groupNoticeOptionKey = "GroupCatalogNotices"

type GroupNotice struct {
	Level        string `json:"level"`
	Message      string `json:"message"`
	SuggestGroup string `json:"suggest_group,omitempty"`
	EndsAt       int64  `json:"ends_at,omitempty"`
}

func readGroupNotices(db *gorm.DB, now int64) (map[string]GroupNotice, error) {
	var row Option
	if err := db.Where(&Option{Key: groupNoticeOptionKey}).Limit(1).Find(&row).Error; err != nil {
		return nil, err
	}
	notices := map[string]GroupNotice{}
	if row.Value != "" && (common.UnmarshalJsonStr(row.Value, &notices) != nil || notices == nil) {
		return nil, ErrInvalidGroupSettings
	}
	if now > 0 {
		maps.DeleteFunc(notices, func(_ string, n GroupNotice) bool { return n.EndsAt != 0 && n.EndsAt <= now })
	}
	return notices, nil
}

// ActiveGroupNotices is server-only. The caller must project both group
// names and suggested destinations onto the current audience's permissions.
func ActiveGroupNotices(ctx context.Context) (map[string]GroupNotice, error) {
	return readGroupNotices(DB.WithContext(ctx), common.GetTimestamp())
}

// SaveGroupNotice serializes the one-group delta with edits, deletions and
// renames. A notice does not change routing, billing or admission revisions.
func SaveGroupNotice(ctx context.Context, group string, notice GroupNotice, identity AuthSessionIdentity) error {
	return SaveGroupIncident(ctx, group, notice, nil, identity)
}

// SaveGroupIncident applies the notice and its optional public announcement
// under the same namespace lock. No change is visible on validation failure.
func SaveGroupIncident(ctx context.Context, group string, notice GroupNotice, announcement *GroupAnnouncement, identity AuthSessionIdentity) error {
	notice.Message = strings.TrimSpace(notice.Message)
	if !validPersonalGroupName(group) || notice.Message != "" && (!slices.Contains([]string{"info", "degraded", "down"}, notice.Level) ||
		utf8.RuneCountInString(notice.Message) > 240 || strings.ContainsRune(notice.Message, 0) ||
		notice.EndsAt < 0 || notice.EndsAt > 253402300799 ||
		notice.SuggestGroup != "" && (!validPersonalGroupName(notice.SuggestGroup) || notice.SuggestGroup == group)) {
		return ErrInvalidGroupSettings
	}
	var published string
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := authorizeGroupRenameTx(tx, &identity); err != nil {
			return err
		}
		ratios, err := groupRatioKeysTx(tx)
		if err != nil {
			return err
		}
		if _, ok := ratios[group]; !ok {
			return ErrGroupMissing
		}
		notices, err := readGroupNotices(tx, common.GetTimestamp())
		if err != nil {
			return err
		}
		if notice.Message == "" {
			delete(notices, group)
		} else {
			if _, ok := ratios[notice.SuggestGroup]; notice.SuggestGroup != "" && !ok {
				return ErrGroupMissing
			}
			notices[group] = notice
		}
		if err := writeGroupCatalogSidecarTx(tx, groupNoticeOptionKey, notices); err != nil {
			return err
		}
		if announcement != nil {
			published, err = writeGroupAnnouncementTx(tx, group, notice, *announcement)
			return err
		}
		return nil
	})
	if err != nil || announcement == nil {
		return err
	}
	// Publish only after both writes are durable. As with UpdateOption, other
	// nodes refresh their public projections via the options sync topic.
	if err := updateOptionMap(announcementOptionKey, published); err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return nil
}

// Resolve each source once against the same pre-edit snapshot. A retired
// name must never re-acquire an old notice when later reused.
func reconcileGroupNoticesTx(tx *gorm.DB, mappings []GroupRenameMapping, ratios map[string]float64) error {
	old, err := readGroupNotices(tx, 0)
	if err != nil || len(old) == 0 {
		return err
	}
	rename := map[string]string{}
	for _, m := range mappings {
		rename[m.From] = m.To
	}
	next := make(map[string]GroupNotice, len(old))
	for group, n := range old {
		if target, ok := rename[group]; ok {
			group = target
		}
		if _, ok := ratios[group]; !ok {
			continue
		}
		if target, ok := rename[n.SuggestGroup]; ok {
			n.SuggestGroup = target
		}
		if _, ok := ratios[n.SuggestGroup]; !ok {
			n.SuggestGroup = ""
		}
		next[group] = n
	}
	if maps.Equal(old, next) {
		return nil
	}
	return writeGroupCatalogSidecarTx(tx, groupNoticeOptionKey, next)
}
