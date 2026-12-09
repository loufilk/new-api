package model

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Ability struct {
	Group     string  `json:"group" gorm:"type:varchar(64);primaryKey;autoIncrement:false"`
	Model     string  `json:"model" gorm:"type:varchar(255);primaryKey;autoIncrement:false"`
	ChannelId int     `json:"channel_id" gorm:"primaryKey;autoIncrement:false;index"`
	Enabled   bool    `json:"enabled"`
	Priority  *int64  `json:"priority" gorm:"bigint;default:0;index"`
	Weight    uint    `json:"weight" gorm:"default:0;index"`
	Tag       *string `json:"tag" gorm:"index"`
}

type AbilityWithChannel struct {
	Ability
	ChannelType int `json:"channel_type"`
}

// liveChannelAbilities is the common source for customer-facing model lists.
// A stale enabled ability alone does not make an offline channel routable.
func liveChannelAbilities() *gorm.DB {
	return DB.Table("abilities").
		Joins("join channels on abilities.channel_id = channels.id").
		Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled)
}

func GetAllEnableAbilityWithChannels() ([]AbilityWithChannel, error) {
	var abilities []AbilityWithChannel
	err := liveChannelAbilities().Select("abilities.*, channels.type as channel_type").Scan(&abilities).Error
	return abilities, err
}

// GetEnabledAbilitiesWithChannelsForGroups returns only abilities that are
// enabled and backed by a currently enabled channel. It is intended for
// pre-flight capability listings, so disabled channels are never advertised.
func GetEnabledAbilitiesWithChannelsForGroups(groups []string) ([]AbilityWithChannel, error) {
	return FindLiveModelAbilities(context.Background(), groups, nil)
}

// FindLiveModelAbilities keeps inventory scope and filtering identical for list
// and detail reads. A nil model requests the complete inventory.
func FindLiveModelAbilities(ctx context.Context, groups []string, exactModel *string) ([]AbilityWithChannel, error) {
	if len(groups) == 0 {
		return []AbilityWithChannel{}, nil
	}
	query := liveChannelAbilitiesForGroups(groups).WithContext(ctx)
	if exactModel != nil {
		query = query.Where("abilities.model = ?", *exactModel)
	}
	var abilities []AbilityWithChannel
	err := query.Select("abilities.*, channels.type as channel_type").Scan(&abilities).Error
	return abilities, err
}

func liveChannelAbilitiesForGroups(groups []string) *gorm.DB {
	return liveChannelAbilities().Where(clause.Eq{
		Column: clause.Column{Table: "abilities", Name: "group"}, Value: groups,
	})
}

// LiveModelNamesByGroup returns each live model once, in Go string order.
// Empty groups have a non-nil list for the JSON catalogue.
func LiveModelNamesByGroup(ctx context.Context, groups []string) (map[string][]string, error) {
	result := make(map[string][]string, len(groups))
	for _, group := range groups {
		result[group] = []string{}
	}
	if len(groups) == 0 {
		return result, nil
	}
	query := liveChannelAbilitiesForGroups(groups).WithContext(ctx)
	columns := query.Statement.Quote(clause.Column{Table: "abilities", Name: "group"}) + " AS group_name, abilities.model"
	if query.Dialector.Name() == "postgres" {
		// Match the original Go deduplication even under a case-insensitive collation.
		columns = `DISTINCT abilities."group" COLLATE "C" AS group_name, abilities.model COLLATE "C" AS model`
	}
	var rows []struct{ GroupName, Model string }
	if err := query.Select(columns).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if names, requested := result[row.GroupName]; requested {
			result[row.GroupName] = append(names, row.Model)
		}
	}
	for group, names := range result {
		slices.Sort(names)
		result[group] = slices.Compact(names)
	}
	return result, nil
}

// LiveChannelGroups tests availability for the requested group names. A single
// enabled channel and ability are sufficient, irrespective of model count.
func LiveChannelGroups(ctx context.Context, groups []string) (map[string]bool, error) {
	available := make(map[string]bool, len(groups))
	if len(groups) == 0 {
		return available, nil
	}
	var names []string
	if DB.Dialector.Name() == "postgres" {
		values, err := common.Marshal(groups)
		if err != nil {
			return nil, err
		}
		// Keep the indexable equality and match the exact Go map key if the
		// column collation considers two different spellings equivalent. Walk the
		// composite primary key so a missing group can also stop immediately.
		live := liveChannelAbilities().Select("1").
			Where(`abilities."group" = requested.name AND abilities."group" COLLATE "C" = requested.name`).
			Order("abilities.model, abilities.channel_id").Limit(1)
		err = DB.WithContext(ctx).Raw(`SELECT requested.name FROM json_array_elements_text(?::json) AS requested(name)
			JOIN LATERAL (?) AS live ON TRUE`, string(values), live).Scan(&names).Error
		if err != nil {
			return nil, err
		}
	} else {
		query := liveChannelAbilitiesForGroups(groups).WithContext(ctx)
		column := query.Statement.Quote(clause.Column{Table: "abilities", Name: "group"})
		if err := query.Select(column).Scan(&names).Error; err != nil {
			return nil, err
		}
	}
	for _, name := range names {
		available[name] = true
	}
	return available, nil
}

func (ability *Ability) BeforeUpdate(tx *gorm.DB) error {
	groupSelected := len(tx.Statement.Selects) == 0
	for _, field := range tx.Statement.Selects {
		if field == "*" || field == "group" || field == "Group" {
			groupSelected = true
			break
		}
	}
	if !groupSelected {
		return nil
	}
	if err := lockGroupNamespace(tx); err != nil {
		return err
	}
	return validateGroupNamesForWriteTx(tx, ability.Group)
}

func GetGroupEnabledModels(group string) []string {
	var models []string
	liveChannelAbilities().
		Where(clause.Eq{Column: clause.Column{Table: "abilities", Name: "group"}, Value: group}).
		Distinct("abilities.model").Pluck("abilities.model", &models)
	return models
}

func GetEnabledModels() []string {
	var models []string
	// Find distinct models
	DB.Table("abilities").Where("enabled = ?", true).Distinct("model").Pluck("model", &models)
	return models
}

func GetAllEnableAbilities() []Ability {
	var abilities []Ability
	DB.Find(&abilities, "enabled = ?", true)
	return abilities
}

func GetChannel(
	group string,
	model string,
	retry int,
	filters []dto.ChannelFilter,
) (*Channel, error) {
	var abilities []Ability
	err := DB.Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true).Order("priority DESC, weight DESC").Find(&abilities).Error
	if err != nil {
		return nil, err
	}
	abilities = filterAbilitiesByConstraints(abilities, model, filters)
	// Like the memory cache, retry with the routing name (for example without
	// @ modifiers) when no channel serves the exact name.
	if normalized := ratio_setting.RoutingMatchModelName(model); len(abilities) == 0 && normalized != "" && normalized != model {
		err = DB.Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, normalized, true).Order("priority DESC, weight DESC").Find(&abilities).Error
		if err != nil {
			return nil, err
		}
		abilities = filterAbilitiesByConstraints(abilities, model, filters)
	}
	if len(abilities) > 0 {
		priorities := make([]int64, 0)
		seen := make(map[int64]bool)
		for _, ability := range abilities {
			priority := int64(0)
			if ability.Priority != nil {
				priority = *ability.Priority
			}
			if !seen[priority] {
				seen[priority] = true
				priorities = append(priorities, priority)
			}
		}
		sort.Slice(priorities, func(i, j int) bool { return priorities[i] > priorities[j] })
		if retry >= len(priorities) {
			retry = len(priorities) - 1
		}
		targetPriority := priorities[max(0, retry)]
		abilities = lo.Filter(abilities, func(ability Ability, _ int) bool {
			return ability.Priority == nil && targetPriority == 0 || ability.Priority != nil && *ability.Priority == targetPriority
		})
	}
	channel := Channel{}
	if len(abilities) > 0 {
		// Randomly choose one
		weightSum := uint(0)
		for _, ability_ := range abilities {
			weightSum += ability_.Weight + 10
		}
		// Randomly choose one
		weight := common.GetRandomInt(int(weightSum))
		for _, ability_ := range abilities {
			weight -= int(ability_.Weight) + 10
			//log.Printf("weight: %d, ability weight: %d", weight, *ability_.Weight)
			if weight <= 0 {
				channel.Id = ability_.ChannelId
				break
			}
		}
	} else {
		return nil, nil
	}
	err = DB.First(&channel, "id = ?", channel.Id).Error
	return &channel, err
}

// filterAbilitiesByConstraints applies the same ChannelSatisfiesFilters
// predicate used by the memory-cache path. A failed channel lookup fails
// closed when a task-plugin identity is required and fails open otherwise.
func filterAbilitiesByConstraints(abilities []Ability, modelName string, filters []dto.ChannelFilter) []Ability {
	if len(abilities) == 0 {
		return nil
	}

	channelIds := make([]int, 0, len(abilities))
	seen := make(map[int]struct{}, len(abilities))
	for _, ability := range abilities {
		if _, ok := seen[ability.ChannelId]; ok {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		channelIds = append(channelIds, ability.ChannelId)
	}

	var channels []*Channel
	if err := DB.Where("id IN ?", channelIds).Find(&channels).Error; err != nil {
		if identityFilterRequiresKey(filters) {
			return nil
		}
		return abilities
	}

	channelsByID := make(map[int]*Channel, len(channels))
	for _, channel := range channels {
		channelsByID[channel.Id] = channel
	}

	filtered := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		channel := channelsByID[ability.ChannelId]
		if ok, _ := ChannelSatisfiesFilters(channel, modelName, filters); ok {
			filtered = append(filtered, ability)
		}
	}
	return filtered
}

func identityFilterRequiresKey(filters []dto.ChannelFilter) bool {
	for _, filter := range filters {
		if filter.Kind == dto.FilterTaskPluginIdentity && filter.TaskPluginKey != "" {
			return true
		}
	}
	return false
}

func (channel *Channel) AddAbilities(tx *gorm.DB) error {
	if tx == nil {
		return DB.Transaction(func(inner *gorm.DB) error {
			return channel.AddAbilities(inner)
		})
	}
	if err := lockGroupNamespace(tx); err != nil {
		return err
	}
	if err := validateJoinedGroupsForWriteTx(tx, string(channel.Group)); err != nil {
		return err
	}
	models_ := strings.Split(channel.Models, ",")
	groups_ := strings.Split(string(channel.Group), ",")
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled,
				Priority:  channel.Priority,
				Weight:    uint(channel.GetWeight()),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}
	if len(abilities) == 0 {
		return nil
	}
	for _, chunk := range lo.Chunk(abilities, 50) {
		err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (channel *Channel) DeleteAbilities() error {
	return DB.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
}

// UpdateAbilities updates abilities of this channel.
// Make sure the channel is completed before calling this function.
func (channel *Channel) UpdateAbilities(tx *gorm.DB) error {
	isNewTx := false
	// 如果没有传入事务，创建新的事务
	if tx == nil {
		tx = DB.Begin()
		if tx.Error != nil {
			return tx.Error
		}
		isNewTx = true
		defer func() {
			if r := recover(); r != nil {
				tx.Rollback()
			}
		}()
	}

	if err := lockGroupNamespace(tx); err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}
	if err := validateJoinedGroupsForWriteTx(tx, string(channel.Group)); err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}

	// First delete all abilities of this channel
	err := tx.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
	if err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}

	// Then add new abilities
	models_ := channel.GetModels()
	groups_ := strings.Split(string(channel.Group), ",")
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled,
				Priority:  channel.Priority,
				Weight:    uint(channel.GetWeight()),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}

	if len(abilities) > 0 {
		for _, chunk := range lo.Chunk(abilities, 50) {
			err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
			if err != nil {
				if isNewTx {
					tx.Rollback()
				}
				return err
			}
		}
	}

	// 如果是新创建的事务，需要提交
	if isNewTx {
		return tx.Commit().Error
	}

	return nil
}

func UpdateAbilityStatus(channelId int, status bool) error {
	return DB.Model(&Ability{}).Where("channel_id = ?", channelId).Select("enabled").Update("enabled", status).Error
}

func UpdateAbilityStatusByTag(tag string, status bool) error {
	return DB.Model(&Ability{}).Where("tag = ?", tag).Select("enabled").Update("enabled", status).Error
}

func UpdateAbilityByTag(tag string, newTag *string, priority *int64, weight *uint) error {
	ability := Ability{}
	if newTag != nil {
		ability.Tag = newTag
	}
	if priority != nil {
		ability.Priority = priority
	}
	if weight != nil {
		ability.Weight = *weight
	}
	return DB.Model(&Ability{}).Where("tag = ?", tag).Updates(ability).Error
}

var fixLock = sync.Mutex{}

func FixAbility() (int, int, error) {
	lock := fixLock.TryLock()
	if !lock {
		return 0, 0, common.NewMessage("A repair task is already running. Please try again later")
	}
	defer fixLock.Unlock()

	// truncate abilities table
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		err := DB.Exec("DELETE FROM abilities").Error
		if err != nil {
			common.SysLog(common.LogText("Delete abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	} else {
		err := DB.Exec("TRUNCATE TABLE abilities").Error
		if err != nil {
			common.SysLog(common.LogText("Truncate abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	}
	var channels []*Channel
	// Find all channels
	err := DB.Model(&Channel{}).Find(&channels).Error
	if err != nil {
		return 0, 0, err
	}
	if len(channels) == 0 {
		return 0, 0, nil
	}
	successCount := 0
	failCount := 0
	for _, chunk := range lo.Chunk(channels, 50) {
		ids := lo.Map(chunk, func(c *Channel, _ int) int { return c.Id })
		// Delete all abilities of this channel
		err = DB.Where("channel_id IN ?", ids).Delete(&Ability{}).Error
		if err != nil {
			common.SysLog(common.LogText("Delete abilities failed: %s", err.Error()))
			failCount += len(chunk)
			continue
		}
		// Then add new abilities
		for _, channel := range chunk {
			err = channel.AddAbilities(nil)
			if err != nil {
				common.SysLog(common.LogText("Add abilities for channel %d failed: %s", channel.Id, err.Error()))
				failCount++
			} else {
				successCount++
			}
		}
	}
	InitChannelCache()
	BumpSyncTopic(SyncTopicChannels)
	return successCount, failCount, nil
}
