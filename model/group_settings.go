package model

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"gorm.io/gorm"
)

// Who may select a group for an API key. The three states replace the
// independent "user selectable" and "exclusive" switches.
const (
	GroupAccessEveryone = "everyone" // offered to every account
	GroupAccessGranted  = "granted"  // only accounts an administrator authorized
	GroupAccessAssigned = "assigned" // only accounts whose own group it is, or a visibility rule
)

const maxGroupAccountRules = 1000

var (
	ErrInvalidGroupSettings = errors.New("invalid group settings")
	ErrGroupExists          = errors.New("a group with this ID already exists")
	ErrGroupMissing         = errors.New("group is no longer configured")
)

// GroupSettings is everything an administrator configures on one group.
type GroupSettings struct {
	Name        string   `json:"name"`
	Ratio       float64  `json:"ratio"`
	TopupRatio  *float64 `json:"topup_ratio"`
	Access      string   `json:"access"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Platform    string   `json:"platform"`
	Icon        string   `json:"icon"`
	SortOrder   int      `json:"sort_order"`
	Badges      []string `json:"badges"`
}

type GroupSettingsSnapshot struct {
	Successors       map[string]string                `json:"successors"`
	Notices          map[string]GroupNotice           `json:"notices"`
	Revision         int64                            `json:"revision"`
	Groups           []GroupSettings                  `json:"groups"`
	PublicLines      map[string]PublicModelLineRecord `json:"public_lines"`
	VisibilityGrants map[string][]string              `json:"visibility_grants"`
}

// GroupSettingsUpdate saves one group. Grant changes are deltas, so an editor
// that listed only some of the authorized accounts cannot revoke the others.
type GroupSettingsUpdate struct {
	GroupSettings
	Create      bool
	GrantUsers  []int
	RevokeUsers []int
	PublicLine  *PublicModelLineSettings
	Unpublish   bool
}

// GroupUsage counts what still points at a group.
type GroupUsage struct {
	Users           int64 `json:"users"`
	Keys            int64 `json:"keys"`
	Channels        int64 `json:"channels"`
	EnabledChannels int64 `json:"enabled_channels"`
	Grants          int64 `json:"grants"`
	PersonalRates   int64 `json:"personal_rates"`
}

// GroupAccountRules lists the group exceptions of one account.
type GroupAccountRules struct {
	UserID      int                `json:"user_id"`
	Username    string             `json:"username"`
	DisplayName string             `json:"display_name"`
	Group       string             `json:"group"`
	Grants      []string           `json:"grants"`
	Rates       map[string]float64 `json:"rates"`
}

// groupSettingsDraft holds the editable maps of one transaction. Other groups'
// numbers stay raw, so saving one group never rewrites another group's price.
type groupSettingsDraft struct {
	ratios           map[string]json.RawMessage
	topups           map[string]json.RawMessage
	usable           map[string]string
	catalog          map[string]GroupCatalogEntry
	extra            map[string]string
	grantsChanged    bool
	publicationGroup string
	publicLine       *PublicModelLineSettings
}

func decodeGroupOption[T any](raw string, target *T) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return common.UnmarshalJsonStr(raw, target)
}

func newGroupSettingsDraft(values map[string]string, catalog map[string]GroupCatalogEntry) (*groupSettingsDraft, error) {
	draft := &groupSettingsDraft{
		ratios:  map[string]json.RawMessage{},
		topups:  map[string]json.RawMessage{},
		usable:  map[string]string{},
		catalog: catalog,
		extra:   map[string]string{},
	}
	if err := decodeGroupOption(values["GroupRatio"], &draft.ratios); err != nil {
		return nil, err
	}
	if err := decodeGroupOption(values["TopupGroupRatio"], &draft.topups); err != nil {
		return nil, err
	}
	if err := decodeGroupOption(values["UserUsableGroups"], &draft.usable); err != nil {
		return nil, err
	}
	return draft, nil
}

func (draft *groupSettingsDraft) group(name string) (GroupSettings, error) {
	entry := draft.catalog[name]
	result := GroupSettings{
		Name: name, Label: entry.Label, Description: entry.Description, Platform: entry.Platform,
		Icon: entry.Icon, SortOrder: entry.SortOrder, Badges: slices.Clone(entry.Badges),
	}
	if result.Badges == nil {
		result.Badges = []string{}
	}
	if err := common.Unmarshal(draft.ratios[name], &result.Ratio); err != nil {
		return result, err
	}
	if raw, ok := draft.topups[name]; ok {
		if err := common.Unmarshal(raw, &result.TopupRatio); err != nil {
			return result, err
		}
	}
	description, listed := draft.usable[name]
	switch {
	case entry.Exclusive:
		result.Access = GroupAccessGranted
	case listed:
		result.Access = GroupAccessEveryone
	default:
		result.Access = GroupAccessAssigned
	}
	// The key picker's older description applies only while the marketplace has
	// none. Many sites filled it with the group's own name, which says nothing.
	if result.Description == "" && description != name && description != entry.Label && !isBuiltinGroupDescription(description) {
		result.Description = description
	}
	return result, nil
}

// The shipped descriptions are source keys the console translates. Storing one
// as marketplace text would show customers the English key instead.
func isBuiltinGroupDescription(value string) bool {
	return value == "Default group" || value == "VIP group"
}

func (draft *groupSettingsDraft) set(item GroupSettings) error {
	ratio, err := common.Marshal(item.Ratio)
	if err != nil {
		return ErrInvalidGroupSettings
	}
	draft.ratios[item.Name] = ratio
	delete(draft.topups, item.Name)
	if item.TopupRatio != nil {
		if draft.topups[item.Name], err = common.Marshal(*item.TopupRatio); err != nil {
			return ErrInvalidGroupSettings
		}
	}
	previous := draft.usable[item.Name]
	delete(draft.usable, item.Name)
	if item.Access == GroupAccessEveryone {
		draft.usable[item.Name] = cmp.Or(strings.TrimSpace(item.Description), strings.TrimSpace(item.Label), item.Name)
		if item.Description == "" && item.Label == "" && isBuiltinGroupDescription(previous) {
			draft.usable[item.Name] = previous
		}
	}
	draft.catalog[item.Name] = GroupCatalogEntry{
		Label: item.Label, Description: item.Description, Platform: item.Platform, Icon: item.Icon,
		SortOrder: item.SortOrder, Badges: item.Badges, Exclusive: item.Access == GroupAccessGranted,
	}
	return nil
}

// options returns only the values that differ from the locked rows.
func (draft *groupSettingsDraft) options(current map[string]string) (map[string]string, error) {
	updates := maps.Clone(draft.extra)
	for key, value := range map[string]any{"GroupRatio": draft.ratios, "TopupGroupRatio": draft.topups, "UserUsableGroups": draft.usable} {
		encoded, err := common.Marshal(value)
		if err != nil {
			return nil, err
		}
		var before any
		if err := decodeGroupOption(current[key], &before); err != nil {
			return nil, err
		}
		var after any
		if err := common.Unmarshal(encoded, &after); err != nil {
			return nil, err
		}
		left, err := common.Marshal(before)
		if err != nil {
			return nil, err
		}
		right, err := common.Marshal(after)
		if err != nil {
			return nil, err
		}
		if string(left) != string(right) {
			updates[key] = string(encoded)
		}
	}
	return updates, nil
}

// updateGroupSettings applies one administrator edit to every place that
// stores a group: rates, selection, marketplace entry and grants commit
// together or not at all.
func updateGroupSettings(ctx context.Context, revision int64, identity AuthSessionIdentity, edit func(*gorm.DB, *groupSettingsDraft, map[string]string) error) (int64, error) {
	if revision < 0 {
		return 0, ErrInvalidGroupSettings
	}
	version := revision
	grantsChanged := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := requireBillingLaneV1NamespaceDrainedTx(tx); err != nil {
			return err
		}
		if err := authorizeGroupRenameTx(tx, &identity); err != nil {
			return err
		}
		if err := validateGroupConfigVersionTx(tx, &revision); err != nil {
			return err
		}
		current, err := lockAndLoadGroupRenameOptions(tx, groupRenameAffectedOptionKeys(GroupRenameApplyRequest{}))
		if err != nil {
			return err
		}
		if err := validateGroupOptionAliases(current, nil); err != nil {
			return err
		}
		if alias := current["group_ratio_setting.group_ratio"]; alias != "" {
			current["GroupRatio"] = alias
		}
		catalog, err := readGroupCatalogTx(tx)
		if err != nil {
			return err
		}
		draft, err := newGroupSettingsDraft(current, maps.Clone(catalog))
		if err != nil {
			return err
		}
		if err := edit(tx, draft, current); err != nil {
			return err
		}
		normalized, err := normalizeGroupCatalog(draft.catalog)
		if err != nil {
			return err
		}
		updates, err := draft.options(current)
		if err != nil {
			return err
		}
		catalogChanged := !maps.EqualFunc(catalog, normalized, func(a, b GroupCatalogEntry) bool {
			return a.Label == b.Label && a.Description == b.Description && a.Platform == b.Platform && a.Icon == b.Icon &&
				a.SortOrder == b.SortOrder && a.Exclusive == b.Exclusive && slices.Equal(a.Badges, b.Badges)
		})
		grantsChanged = draft.grantsChanged
		if !catalogChanged && !grantsChanged && len(updates) == 0 && draft.publicationGroup == "" {
			return nil
		}
		// Rates alone could always be edited during the staged rollout; the
		// marketplace entry and grants belong to the newer schema.
		if (catalogChanged || grantsChanged || draft.publicationGroup != "") && !common.IM21RolloutActive() {
			return common.ErrIM21RolloutLocked
		}
		synchronizeGroupOptionAliases(current, updates)
		for key, value := range updates {
			if err := validateOptionValue(key, value); err != nil {
				return err
			}
			if err := upsertGroupRenameOption(tx, key, value); err != nil {
				return err
			}
		}
		if catalogChanged {
			if err := writeGroupCatalogTx(tx, normalized); err != nil {
				return err
			}
		}
		if draft.publicLine != nil {
			previous, err := readPublicModelLineRecords(tx)
			if err != nil {
				return err
			}
			// Merge the one edited line into the locked snapshot. Never accept
			// a stale client-side copy of the other groups' publications.
			requested := make(map[string]PublicModelLineSettings, len(previous)+1)
			for name, record := range previous {
				requested[name] = record.PublicModelLineSettings
			}
			requested[draft.publicationGroup] = *draft.publicLine
			if _, err := replacePublicLinesTx(tx, previous, requested); err != nil {
				return err
			}
		}
		version, err = advanceGroupConfigVersionTx(tx, &marketTransition{before: current, after: updates})
		if err != nil {
			return err
		}
		return retirePublicModelLinesTx(tx, func(name string) bool {
			return normalized[name].Exclusive || (draft.publicationGroup == name && draft.publicLine == nil)
		})
	})
	if err != nil {
		return 0, err
	}
	if version != revision {
		if grantsChanged {
			speedGroupEntitlementsCache.invalidate()
		}
		commitGroupCatalogVersion(version)
	}
	return version, nil
}

// SaveGroupSettings creates or replaces one group.
func SaveGroupSettings(ctx context.Context, revision int64, update GroupSettingsUpdate, identity AuthSessionIdentity) (int64, error) {
	if !validPersonalGroupName(update.Name) || !validGroupRate(update.Ratio) ||
		update.TopupRatio != nil && !validGroupRate(*update.TopupRatio) ||
		!slices.Contains([]string{GroupAccessEveryone, GroupAccessGranted, GroupAccessAssigned}, update.Access) ||
		len(update.GrantUsers)+len(update.RevokeUsers) > maxGroupAccountRules ||
		update.PublicLine != nil && (update.Unpublish || update.Access != GroupAccessEveryone) ||
		len(update.GrantUsers) > 0 && update.Access != GroupAccessGranted {
		return 0, ErrInvalidGroupSettings
	}
	return updateGroupSettings(ctx, revision, identity, func(tx *gorm.DB, draft *groupSettingsDraft, _ map[string]string) error {
		_, exists := draft.ratios[update.Name]
		if update.Create && exists {
			return ErrGroupExists
		}
		if !update.Create && !exists {
			return ErrGroupMissing
		}
		if err := draft.set(update.GroupSettings); err != nil {
			return err
		}
		if update.PublicLine != nil || update.Unpublish {
			draft.publicationGroup = update.Name
			draft.publicLine = update.PublicLine
		}
		revoke := tx.Where("group_name = ?", update.Name)
		if update.Access == GroupAccessGranted {
			// Turning a group public or assigned-only drops every grant with it.
			revoke = revoke.Where("user_id IN ?", append([]int{0}, update.RevokeUsers...))
		}
		revoked := revoke.Delete(&UserGroupEntitlement{})
		if revoked.Error != nil {
			return revoked.Error
		}
		granted, err := grantGroupUsersTx(tx, update.Name, update.GrantUsers)
		draft.grantsChanged = revoked.RowsAffected > 0 || granted
		return err
	})
}

func grantGroupUsersTx(tx *gorm.DB, group string, users []int) (bool, error) {
	if len(users) == 0 {
		return false, nil
	}
	users = slices.Clone(users)
	slices.Sort(users)
	users = slices.Compact(users)
	// The row lock keeps an account from being deleted while it gains access.
	var found []User
	if err := lockForUpdate(tx).Select("id").Where("id IN ?", users).Order("id").Find(&found).Error; err != nil {
		return false, err
	}
	if len(found) != len(users) {
		return false, gorm.ErrRecordNotFound
	}
	var existing []int
	if err := tx.Model(&UserGroupEntitlement{}).Where("group_name = ? AND user_id IN ?", group, users).Pluck("user_id", &existing).Error; err != nil {
		return false, err
	}
	rows := make([]UserGroupEntitlement, 0, len(users))
	for _, user := range users {
		if !slices.Contains(existing, user) {
			rows = append(rows, UserGroupEntitlement{UserID: user, GroupName: group})
		}
	}
	if len(rows) == 0 {
		return false, nil
	}
	return true, tx.Create(&rows).Error
}

func validGroupRate(value float64) bool {
	return value >= 0 && value <= 10000 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

// UpdateGroupRates changes the base rate of several existing groups at once.
func UpdateGroupRates(ctx context.Context, revision int64, rates map[string]float64, identity AuthSessionIdentity) (int64, error) {
	if len(rates) == 0 {
		return 0, ErrInvalidGroupSettings
	}
	for _, rate := range rates {
		if !validGroupRate(rate) {
			return 0, ErrInvalidGroupSettings
		}
	}
	return updateGroupSettings(ctx, revision, identity, func(_ *gorm.DB, draft *groupSettingsDraft, _ map[string]string) error {
		for name, rate := range rates {
			if _, exists := draft.ratios[name]; !exists {
				return ErrGroupMissing
			}
			encoded, err := common.Marshal(rate)
			if err != nil {
				return ErrInvalidGroupSettings
			}
			draft.ratios[name] = encoded
		}
		return nil
	})
}

// DeleteGroupSettings removes a group and every setting that only describes it.
// Accounts, keys, channels, plans, plugins and personal rates are never touched;
// while any of them still uses the group the deletion is refused.
func DeleteGroupSettings(ctx context.Context, revision int64, name string, identity AuthSessionIdentity) (int64, error) {
	if !validPersonalGroupName(name) || name == "default" {
		return 0, ErrInvalidGroupSettings
	}
	return updateGroupSettings(ctx, revision, identity, func(tx *gorm.DB, draft *groupSettingsDraft, current map[string]string) error {
		if _, exists := draft.ratios[name]; !exists {
			return ErrGroupMissing
		}
		if err := draft.remove(current, name); err != nil {
			return err
		}
		revoked := tx.Where("group_name = ?", name).Delete(&UserGroupEntitlement{})
		if revoked.Error != nil {
			return revoked.Error
		}
		draft.grantsChanged = revoked.RowsAffected > 0
		// Check the state this edit leaves behind. The catalogue row must go
		// first: it is itself one of the references being looked for.
		if err := writeGroupCatalogTx(tx, draft.catalog); err != nil {
			return err
		}
		effective, err := draft.options(current)
		if err != nil {
			return err
		}
		// Check the same post-delete values that updateGroupSettings will
		// persist, including both legacy rate aliases.
		synchronizeGroupOptionAliases(current, effective)
		for key, value := range current {
			if _, changed := effective[key]; !changed {
				effective[key] = value
			}
		}
		_, autoRefs, err := scanGroupRenameTokenAutoGroups(tx, &groupRenamePlan{})
		if err != nil {
			return err
		}
		referenced, err := groupRenameNameStillReferenced(tx, name, effective, "GroupRatio", autoRefs)
		if err != nil {
			return err
		}
		if referenced {
			return ErrGroupRenameReferencedGroup
		}
		return nil
	})
}

func (draft *groupSettingsDraft) remove(current map[string]string, name string) error {
	delete(draft.ratios, name)
	delete(draft.topups, name)
	delete(draft.usable, name)
	delete(draft.catalog, name)

	overrides := map[string]map[string]json.RawMessage{}
	if err := decodeGroupOption(current["GroupGroupRatio"], &overrides); err != nil {
		return err
	}
	delete(overrides, name)
	for userGroup, rates := range overrides {
		delete(rates, name)
		if len(rates) == 0 {
			delete(overrides, userGroup)
		}
	}
	visibility := map[string]map[string]string{}
	if err := decodeGroupOption(current["group_ratio_setting.group_special_usable_group"], &visibility); err != nil {
		return err
	}
	delete(visibility, name)
	for userGroup, rules := range visibility {
		for _, key := range []string{name, "+:" + name, "-:" + name} {
			delete(rules, key)
		}
		if len(rules) == 0 {
			delete(visibility, userGroup)
		}
	}
	order := []string{}
	if err := decodeGroupOption(current["AutoGroups"], &order); err != nil {
		return err
	}
	order = slices.DeleteFunc(order, func(group string) bool { return group == name })
	limits := map[string]json.RawMessage{}
	if err := decodeGroupOption(current["ModelRequestRateLimitGroup"], &limits); err != nil {
		return err
	}
	delete(limits, name)
	exempt := slices.DeleteFunc(strings.Split(current[setting.SensitiveCheckExemptGroupsOptionKey], "\n"), func(group string) bool {
		return group == name
	})

	for key, value := range map[string]any{
		"GroupGroupRatio": overrides, "group_ratio_setting.group_special_usable_group": visibility,
		"AutoGroups": order, "ModelRequestRateLimitGroup": limits,
	} {
		used, err := groupRenameOptionContainsKey(key, current[key], name)
		if err != nil {
			return err
		}
		if !used {
			continue
		}
		encoded, err := common.Marshal(value)
		if err != nil {
			return err
		}
		draft.extra[key] = string(encoded)
	}
	if joined := strings.Join(exempt, "\n"); joined != current[setting.SensitiveCheckExemptGroupsOptionKey] {
		draft.extra[setting.SensitiveCheckExemptGroupsOptionKey] = joined
	}
	return nil
}

// ReadGroupSettings reads every group from one statement on the primary, so
// the revision always belongs to the values shown.
func ReadGroupSettings(ctx context.Context) (*GroupSettingsSnapshot, error) {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	const visibilityKey = "group_ratio_setting.group_special_usable_group"
	keys := []string{
		"GroupRatio", "group_ratio_setting.group_ratio", "TopupGroupRatio", "UserUsableGroups", visibilityKey,
		groupCatalogOptionKey, groupCatalogIconsOptionKey, groupCatalogBadgesOptionKey, groupConfigVersionOptionKey,
	}
	var rows []Option
	if err := DB.WithContext(bounded).Where(map[string]any{"key": keys}).Find(&rows).Error; err != nil {
		return nil, err
	}
	values := map[string]string{groupConfigVersionOptionKey: "0"}
	for _, key := range []string{"GroupRatio", "TopupGroupRatio", "UserUsableGroups", visibilityKey} {
		values[key] = groupRenameMemoryOptionValue(key)
	}
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	if alias := values["group_ratio_setting.group_ratio"]; alias != "" {
		values["GroupRatio"] = alias
	}
	revision, err := strconv.ParseInt(strings.TrimSpace(values[groupConfigVersionOptionKey]), 10, 64)
	if err != nil || revision < 0 {
		return nil, ErrGroupConfigChanged
	}
	catalog, err := parseGroupCatalog(values[groupCatalogOptionKey], values[groupCatalogIconsOptionKey], values[groupCatalogBadgesOptionKey])
	if err != nil {
		return nil, err
	}
	draft, err := newGroupSettingsDraft(values, catalog)
	if err != nil {
		return nil, err
	}
	snapshot := &GroupSettingsSnapshot{Revision: revision, Groups: make([]GroupSettings, 0, len(draft.ratios))}
	// The assigned mode keeps explicit additions. Report them under the
	// same revision even for currently exclusive groups being edited.
	var rules map[string]map[string]string
	if err := decodeGroupOption(values[visibilityKey], &rules); err != nil {
		return nil, err
	}
	snapshot.VisibilityGrants = make(map[string][]string)
	for source, entries := range rules {
		for key := range entries {
			target := strings.TrimPrefix(key, "+:")
			if strings.HasPrefix(key, "-:") || target == source {
				continue
			}
			snapshot.VisibilityGrants[target] = append(snapshot.VisibilityGrants[target], source)
		}
	}
	for target, sources := range snapshot.VisibilityGrants {
		slices.Sort(sources)
		snapshot.VisibilityGrants[target] = slices.Compact(sources)
	}
	for name := range draft.ratios {
		if name == "auto" || name == "all" {
			continue
		}
		group, err := draft.group(name)
		if err != nil {
			return nil, err
		}
		snapshot.Groups = append(snapshot.Groups, group)
	}
	slices.SortFunc(snapshot.Groups, func(a, b GroupSettings) int {
		return cmp.Or(cmp.Compare(a.SortOrder, b.SortOrder), cmp.Compare(a.Name, b.Name))
	})
	snapshot.Successors, err = readSuccessors(DB.WithContext(bounded))
	if err != nil {
		return nil, err
	}
	snapshot.Notices, err = ActiveGroupNotices(bounded)
	if err != nil {
		return nil, err
	}
	snapshot.PublicLines, err = readPublicModelLineRecords(DB.WithContext(bounded))
	if errors.Is(err, ErrInvalidPublicModelLines) {
		// Damaged presentation data must not hide the groups themselves.
		snapshot.PublicLines, err = map[string]PublicModelLineRecord{}, nil
	}
	return snapshot, err
}

// ReadGroupUsage counts references per group for the administrator's list.
func ReadGroupUsage(ctx context.Context) (map[string]GroupUsage, error) {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db := DB.WithContext(bounded)
	usage := make(map[string]GroupUsage)
	count := func(model any, column string, add func(*GroupUsage, int64)) error {
		var rows []struct {
			Name  string
			Total int64
		}
		if err := db.Model(model).Select(column + " AS name, COUNT(*) AS total").Group(column).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			item := usage[row.Name]
			add(&item, row.Total)
			usage[row.Name] = item
		}
		return nil
	}
	if err := count(&User{}, commonGroupCol, func(item *GroupUsage, total int64) { item.Users = total }); err != nil {
		return nil, err
	}
	if err := count(&Token{}, commonGroupCol, func(item *GroupUsage, total int64) { item.Keys = total }); err != nil {
		return nil, err
	}
	if err := count(&UserGroupEntitlement{}, "group_name", func(item *GroupUsage, total int64) { item.Grants = total }); err != nil {
		return nil, err
	}
	var channels []Channel
	if err := db.Select("group", "status").Find(&channels).Error; err != nil {
		return nil, err
	}
	for _, channel := range channels {
		for name := range strings.SplitSeq(string(channel.Group), ",") {
			item := usage[name]
			item.Channels++
			if channel.Status == common.ChannelStatusEnabled {
				item.EnabledChannels++
			}
			usage[name] = item
		}
	}
	policies, err := listUserGroupPricing(db, nil)
	if err != nil {
		return nil, err
	}
	for _, policy := range policies {
		for name := range policy.Ratios {
			item := usage[name]
			item.PersonalRates++
			usage[name] = item
		}
	}
	return usage, nil
}

func listUserGroupPricing(db *gorm.DB, users []int) ([]UserGroupPricing, error) {
	query := db.Where("ratios_json <> ? AND user_id IN (?)", "{}", db.Model(&User{}).Select("id"))
	if users != nil {
		query = query.Where("user_id IN ?", users)
	}
	var policies []UserGroupPricing
	if err := query.Order("user_id").Find(&policies).Error; err != nil {
		return nil, err
	}
	for i := range policies {
		if err := policies[i].decodeRatios(); err != nil {
			return nil, err
		}
	}
	return policies, nil
}

// ListGroupAccountRules returns the accounts that have their own rate or were
// authorized for a restricted group. truncated reports a list cut at the cap.
func ListGroupAccountRules(ctx context.Context) (accounts []GroupAccountRules, truncated bool, err error) {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db := DB.WithContext(bounded)
	var users []User
	err = db.Select("id", "username", "display_name", "group").
		Where("id IN (?) OR id IN (?)",
			db.Model(&UserGroupEntitlement{}).Select("user_id"),
			db.Model(&UserGroupPricing{}).Where("ratios_json <> ?", "{}").Select("user_id")).
		Order("id").Limit(maxGroupAccountRules + 1).Find(&users).Error
	if err != nil {
		return nil, false, err
	}
	if len(users) > maxGroupAccountRules {
		users, truncated = users[:maxGroupAccountRules], true
	}
	accounts = make([]GroupAccountRules, len(users))
	ids := make([]int, len(users))
	index := make(map[int]*GroupAccountRules, len(users))
	for i, user := range users {
		accounts[i] = GroupAccountRules{UserID: user.Id, Username: user.Username, DisplayName: user.DisplayName, Group: user.Group, Grants: []string{}, Rates: map[string]float64{}}
		ids[i], index[user.Id] = user.Id, &accounts[i]
	}
	if len(users) == 0 {
		return accounts, false, nil
	}
	var grants []UserGroupEntitlement
	if err := db.Where("user_id IN ?", ids).Order("group_name").Find(&grants).Error; err != nil {
		return nil, false, err
	}
	for _, grant := range grants {
		index[grant.UserID].Grants = append(index[grant.UserID].Grants, grant.GroupName)
	}
	policies, err := listUserGroupPricing(db, ids)
	if err != nil {
		return nil, false, err
	}
	for _, policy := range policies {
		index[policy.UserID].Rates = policy.Ratios
	}
	return accounts, truncated, nil
}
