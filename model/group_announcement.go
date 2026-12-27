package model

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const announcementOptionKey = "console_setting.announcements"

type GroupAnnouncement struct {
	Content  string
	Revision int64
}

type GroupAnnouncementValidationError struct{ Cause error }

func (e *GroupAnnouncementValidationError) Error() string { return e.Cause.Error() }

func writeGroupAnnouncementTx(tx *gorm.DB, group string, notice GroupNotice, announcement GroupAnnouncement) error {
	if err := validateGroupConfigVersionTx(tx, &announcement.Revision); err != nil {
		return err
	}
	// Public announcements are more widely visible than per-user notices.
	// Never let an old page publish after the audience has been restricted.
	values, err := lockAndLoadGroupRenameOptions(tx, []string{"UserUsableGroups"})
	if err != nil {
		return err
	}
	var usable map[string]string
	if err := decodeGroupOption(values["UserUsableGroups"], &usable); err != nil {
		return err
	}
	catalog, err := readGroupCatalogTx(tx)
	if err != nil {
		return err
	}
	content := strings.TrimSpace(announcement.Content)
	if _, ok := usable[group]; !ok || catalog[group].Exclusive || content == "" || strings.ContainsRune(content, 0) {
		return ErrInvalidGroupSettings
	}

	raw, err := lockAnnouncementListTx(tx, true)
	if err != nil {
		return err
	}
	next, err := mergeGroupAnnouncement(raw, group, notice, content, time.Now().UTC())
	if err != nil {
		return err
	}
	return upsertGroupRenameOption(tx, announcementOptionKey, next)
}

// Re-read the winning row under lock if another writer has already migrated
// the legacy list. Do not create an empty option for unrelated group edits.
func lockAnnouncementListTx(tx *gorm.DB, create bool) (string, error) {
	var row Option
	result := lockForUpdate(tx).Where(&Option{Key: announcementOptionKey}).Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected != 0 {
		return row.Value, result.Error
	}
	var legacy Option
	if err := lockForUpdate(tx).Where(&Option{Key: "Announcements"}).Limit(1).Find(&legacy).Error; err != nil {
		return "", err
	}
	if !create && legacy.Value == "" {
		return "", nil
	}
	row = Option{Key: announcementOptionKey, Value: legacy.Value}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(&row).Error; err != nil {
		return "", err
	}
	if err := lockForUpdate(tx).Where(&Option{Key: announcementOptionKey}).First(&row).Error; err != nil {
		return "", err
	}
	return row.Value, nil
}

func mergeGroupAnnouncement(raw, group string, notice GroupNotice, content string, now time.Time) (string, error) {
	// A notice that has already expired is invisible to users. Do not post a
	// public outage announcement for it, even if the form sat open for a while.
	if notice.Message != "" && notice.EndsAt != 0 && notice.EndsAt <= now.Unix() {
		return "", ErrInvalidGroupSettings
	}
	var items []map[string]any
	if raw != "" {
		if err := console_setting.ValidateConsoleSettings(raw, "Announcements"); err != nil {
			return "", &GroupAnnouncementValidationError{Cause: err}
		}
		if err := common.UnmarshalJsonStr(raw, &items); err != nil {
			return "", err
		}
	}
	var target map[string]any
	var latest time.Time
	highest := float64(len(items))
	for _, item := range items {
		if id, ok := item["id"].(float64); ok && id > highest {
			highest = id
		}
		if item["group"] != group || item["type"] == "success" {
			continue
		}
		date, _ := item["publishDate"].(string)
		stamp, err := time.Parse(time.RFC3339, date)
		if err == nil && (target == nil || stamp.After(latest)) {
			target, latest = item, stamp
		}
	}
	if target == nil {
		if highest >= 9007199254740991 {
			return "", ErrInvalidGroupSettings
		}
		target = map[string]any{"id": highest + 1}
		items = append(items, target)
	}
	target["content"] = content
	target["publishDate"] = now.Format(time.RFC3339Nano)
	if notice.Message == "" {
		delete(target, "group")
		target["type"] = "success"
	} else {
		target["group"] = group
		target["type"] = map[string]string{"down": "error", "degraded": "warning", "info": "default"}[notice.Level]
	}
	encoded, err := common.Marshal(items)
	if err != nil {
		return "", err
	}
	value := string(encoded)
	if err := console_setting.ValidateConsoleSettings(value, "Announcements"); err != nil {
		return "", &GroupAnnouncementValidationError{Cause: err}
	}
	return value, nil
}

// The announcement body is public, administrator-written history. Only its
// private link follows a rename. Retiring a name must not give a future group
// with the same name ownership of a previous incident.
func reconcileGroupAnnouncementLinksTx(tx *gorm.DB, change *marketTransition, ratios map[string]float64) error {
	targets := make(map[string]string, len(change.mappings))
	if raw := change.before["GroupRatio"]; raw != "" && change.after["GroupRatio"] != "" && raw != change.after["GroupRatio"] {
		var original map[string]json.RawMessage
		if err := common.UnmarshalJsonStr(raw, &original); err != nil {
			return err
		}
		for name := range original {
			if _, exists := ratios[name]; !exists {
				targets[name] = ""
			}
		}
	}
	for _, m := range change.mappings {
		targets[m.From] = m.To
	}
	if len(targets) == 0 {
		return nil
	}

	raw, err := lockAnnouncementListTx(tx, false)
	if err != nil || raw == "" {
		return err
	}
	var list []map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(raw, &list); err != nil {
		// Malformed presentation data must never block an access change.
		return nil
	}
	changed := false
	for _, item := range list {
		var source string
		if raw, ok := item["group"]; !ok || common.Unmarshal(raw, &source) != nil {
			continue
		}
		target, affected := targets[source]
		if !affected {
			continue
		}
		if target == "" {
			delete(item, "group")
		} else {
			key, err := common.Marshal(target)
			if err != nil {
				return err
			}
			item["group"] = key
		}
		changed = true
	}
	if !changed {
		return nil
	}
	encoded, err := common.Marshal(list)
	if err != nil {
		return err
	}
	return upsertGroupRenameOption(tx, announcementOptionKey, string(encoded))
}

// A writer may be descheduled after commit while another administrator
// publishes or renames a group. Refresh from storage under the same mutex as
// reloadGroupRuntimeOptions, not from the earlier transaction's stale JSON.
func publishCommittedAnnouncements() error {
	groupRenameRuntimeApplyMutex.Lock()
	defer groupRenameRuntimeApplyMutex.Unlock()
	var latest Option
	if err := DB.Where(&Option{Key: announcementOptionKey}).First(&latest).Error; err != nil {
		return err
	}
	return updateOptionMap(announcementOptionKey, latest.Value)
}
