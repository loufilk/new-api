package model

import (
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"gorm.io/gorm"
)

const (
	NameRuleExact = iota
	NameRulePrefix
	NameRuleContains
	NameRuleSuffix
)

type ModelSquareState string

const (
	ModelSquareVisible     ModelSquareState = "visible"
	ModelSquareUnavailable ModelSquareState = "unavailable"
	ModelSquareHidden      ModelSquareState = "hidden"
	ModelSquarePartial     ModelSquareState = "partial"
)

type BoundChannel struct {
	Name string `json:"name"`
	Type int    `json:"type"`
}

type Model struct {
	Id                 int            `json:"id"`
	ModelName          string         `json:"model_name" gorm:"size:128;not null;uniqueIndex:uk_model_name_delete_at,priority:1"`
	Description        string         `json:"description,omitempty" gorm:"type:text"`
	Icon               string         `json:"icon,omitempty" gorm:"type:varchar(128)"`
	Tags               string         `json:"tags,omitempty" gorm:"type:varchar(255)"`
	VendorID           int            `json:"vendor_id,omitempty" gorm:"index"`
	Endpoints          string         `json:"endpoints,omitempty" gorm:"type:text"`
	SupportedEndpoints []string       `json:"supported_endpoints,omitempty" gorm:"-"`
	Status             int            `json:"status" gorm:"default:1"`
	SyncOfficial       int            `json:"sync_official" gorm:"default:1"`
	CreatedTime        int64          `json:"created_time" gorm:"bigint"`
	UpdatedTime        int64          `json:"updated_time" gorm:"bigint"`
	DeletedAt          gorm.DeletedAt `json:"-" gorm:"index;uniqueIndex:uk_model_name_delete_at,priority:2"`

	// 模型元数据（目录字段，未知值保持 NULL/空，不由模型名推断）。
	// 数组字段以 JSON 数组字符串形式存储（与 endpoints 一致），读取侧负责解析与降级。
	ContextLength     *int                   `json:"context_length,omitempty" gorm:"bigint"`
	MaxOutputTokens   *int                   `json:"max_output_tokens,omitempty" gorm:"bigint"`
	KnowledgeCutoff   string                 `json:"knowledge_cutoff,omitempty" gorm:"type:varchar(64)"`
	ReleaseDate       string                 `json:"release_date,omitempty" gorm:"type:varchar(64)"`
	ParameterCount    string                 `json:"parameter_count,omitempty" gorm:"type:varchar(64)"`
	InputModalities   string                 `json:"input_modalities,omitempty" gorm:"type:text"`
	OutputModalities  string                 `json:"output_modalities,omitempty" gorm:"type:text"`
	Capabilities      string                 `json:"capabilities,omitempty" gorm:"type:text"`
	DisplayCategories ModelDisplayCategories `json:"display_categories,omitempty" gorm:"type:text"`
	// BonusEligible 三态：nil=尚未配置，false=不可用，true=可用。不使用 GORM default 标签。
	BonusEligible *bool `json:"bonus_eligible,omitempty"`

	BoundChannels []BoundChannel `json:"bound_channels,omitempty" gorm:"-"`
	EnableGroups  []string       `json:"enable_groups,omitempty" gorm:"-"`
	QuotaTypes    []int          `json:"quota_types,omitempty" gorm:"-"`
	NameRule      int            `json:"name_rule" gorm:"default:0"`

	MatchedModels []string `json:"matched_models,omitempty" gorm:"-"`
	MatchedCount  int      `json:"matched_count,omitempty" gorm:"-"`
	// Admin-only concrete pricing targets include configured but inactive channels.
	PricingCandidates []string `json:"pricing_candidates,omitempty" gorm:"-"`

	HasMetadata            bool             `json:"has_metadata" gorm:"-"`
	ConfiguredChannelCount int              `json:"configured_channel_count" gorm:"-"`
	SquareState            ModelSquareState `json:"square_state" gorm:"-"`
}

// MatchesName applies a metadata rule to a concrete channel model name.
func (mi *Model) MatchesName(name string) bool {
	switch mi.NameRule {
	case NameRulePrefix:
		return strings.HasPrefix(name, mi.ModelName)
	case NameRuleSuffix:
		return strings.HasSuffix(name, mi.ModelName)
	case NameRuleContains:
		return strings.Contains(name, mi.ModelName)
	default:
		return name == mi.ModelName
	}
}

// Index prefix or suffix rules by byte length. The stored index preserves record
// order when a name matches several patterns of different lengths.
type modelAffixBucket struct {
	length   int
	patterns map[string]int
}

type modelAffixes []modelAffixBucket

func (rules modelAffixes) add(pattern string, index int) modelAffixes {
	for _, bucket := range rules {
		if bucket.length == len(pattern) {
			if _, exists := bucket.patterns[pattern]; !exists {
				bucket.patterns[pattern] = index
			}
			return rules
		}
	}
	return append(rules, modelAffixBucket{length: len(pattern), patterns: map[string]int{pattern: index}})
}

func (rules modelAffixes) first(name string, suffix bool) int {
	best := -1
	for _, bucket := range rules {
		length := bucket.length
		if length > len(name) {
			continue
		}
		part := name[:length]
		if suffix {
			part = name[len(name)-length:]
		}
		if index, ok := bucket.patterns[part]; ok && (best == -1 || index < best) {
			best = index
		}
	}
	return best
}

// Exact records are always included. For unmatched names, prefix precedes
// suffix, then contains. The first record in each wildcard class wins.
func resolveModelMetadata(records []Model, names []string) map[string]*Model {
	resolved := make(map[string]*Model, min(len(records), len(names)))
	// Keep the common single-width bucket for each rule class on the stack.
	var prefixBuckets, suffixBuckets [1]modelAffixBucket
	prefixes, suffixes := modelAffixes(prefixBuckets[:0]), modelAffixes(suffixBuckets[:0])
	var contains []*Model
	for i := range records {
		row := &records[i]
		switch row.NameRule {
		case NameRuleExact:
			resolved[row.ModelName] = row
		case NameRulePrefix:
			prefixes = prefixes.add(row.ModelName, i)
		case NameRuleSuffix:
			suffixes = suffixes.add(row.ModelName, i)
		case NameRuleContains:
			contains = append(contains, row)
		}
	}
	if len(prefixes)+len(suffixes)+len(contains) == 0 {
		return resolved
	}
	for _, name := range names {
		if resolved[name] != nil {
			continue
		}
		if i := prefixes.first(name, false); i >= 0 {
			resolved[name] = &records[i]
		} else if i := suffixes.first(name, true); i >= 0 {
			resolved[name] = &records[i]
		} else {
			for _, row := range contains {
				if strings.Contains(name, row.ModelName) {
					resolved[name] = row
					break
				}
			}
		}
	}
	return resolved
}

// FillModelSquareStates applies the same metadata policy as the public catalog
// to live routes, then aggregates concrete models for metadata rule rows.
func FillModelSquareStates(rows []*Model, configured map[string][]int, connections []ModelConnection) error {
	var metadata []Model
	if err := DB.Select("model_name", "name_rule", "status").Find(&metadata).Error; err != nil {
		return err
	}
	states := make(map[string]ModelSquareState, len(configured))
	for name := range configured {
		states[name] = ModelSquareUnavailable
	}
	for _, row := range rows {
		if row != nil && row.NameRule == NameRuleExact {
			states[row.ModelName] = ModelSquareUnavailable
		}
	}
	for _, connection := range connections {
		if _, known := states[connection.Model]; known {
			states[connection.Model] = ModelSquareVisible
		}
	}
	resolved := resolveModelMetadata(metadata, slices.Collect(maps.Keys(states)))
	for name := range states {
		if policy := resolved[name]; policy != nil && policy.Status != 1 {
			states[name] = ModelSquareHidden
		}
	}
	for _, row := range rows {
		if row == nil {
			continue
		}
		if row.NameRule == NameRuleExact {
			row.SquareState = states[row.ModelName]
			continue
		}
		total, visible, hidden := 0, 0, 0
		for name := range configured {
			if !row.MatchesName(name) {
				continue
			}
			total++
			switch states[name] {
			case ModelSquareVisible:
				visible++
			case ModelSquareHidden:
				hidden++
			}
		}
		row.SquareState = ModelSquareUnavailable
		switch {
		case total == 0:
			if row.Status != 1 {
				row.SquareState = ModelSquareHidden
			}
		case hidden == total:
			row.SquareState = ModelSquareHidden
		case visible == total:
			row.SquareState = ModelSquareVisible
		case visible > 0:
			row.SquareState = ModelSquarePartial
		}
	}
	return nil
}

// GetConfiguredModelChannels includes disabled channels and reads no credentials.
func GetConfiguredModelChannels() (map[string][]int, error) {
	var channels []Channel
	if err := DB.Select("id", "models").Find(&channels).Error; err != nil {
		return nil, err
	}
	configured := make(map[string][]int)
	for _, channel := range channels {
		for _, name := range normalizeLookupValues(channel.GetModels()) {
			configured[name] = append(configured[name], channel.Id)
		}
	}
	return configured, nil
}

// SearchModelsWithChannels augments metadata with concrete configured names.
// Synthetic rows never persist and never affect the public pricing catalog.
func SearchModelsWithChannels(keyword, vendor, status, syncOfficial string, offset, limit int) ([]*Model, int64, error) {
	records, _, err := SearchModels(keyword, vendor, status, syncOfficial, 0, -1)
	if err != nil {
		return nil, 0, err
	}
	_, filterStatus := parseModelStatusFilter(status)
	_, filterSync := parseModelSyncFilter(syncOfficial)
	if !filterStatus && !filterSync && (vendor == "" || vendor == "0") {
		configured, err := GetConfiguredModelChannels()
		if err != nil {
			return nil, 0, err
		}
		var exactNames []string
		if err := DB.Model(&Model{}).Where("name_rule = ?", NameRuleExact).Pluck("model_name", &exactNames).Error; err != nil {
			return nil, 0, err
		}
		for _, name := range exactNames {
			delete(configured, name)
		}
		names := make([]string, 0, len(configured))
		for name := range configured {
			if keyword == "" || strings.Contains(strings.ToLower(name), strings.ToLower(keyword)) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			records = append(records, &Model{ModelName: name, NameRule: NameRuleExact})
		}
	}
	total := len(records)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []*Model{}, int64(total), nil
	}
	end := total
	if limit >= 0 && limit < total-offset {
		end = offset + limit
	}
	return records[offset:end], int64(total), nil
}

func (mi *Model) Insert() error {
	normalized, err := mi.DisplayCategories.Normalize()
	if err != nil {
		return err
	}
	mi.DisplayCategories = normalized
	err = metadataTransaction(func(tx *gorm.DB) error {
		if err := validateModelVendor(tx, mi.VendorID); err != nil {
			return err
		}
		now := common.GetTimestamp()
		mi.CreatedTime, mi.UpdatedTime = now, now
		status, syncOfficial := mi.Status, mi.SyncOfficial
		if err := tx.Create(mi).Error; err != nil {
			return err
		}
		mi.Status, mi.SyncOfficial = status, syncOfficial
		return tx.Model(&Model{}).Where("id = ?", mi.Id).Updates(map[string]any{"status": status, "sync_official": syncOfficial}).Error
	})
	// A transaction error can be a lost COMMIT acknowledgement. Cache eviction
	// is safe even after rollback; retaining a possibly revoked grant is not.
	InvalidatePricingCache()
	InvalidateModelBonusEligibleCache()
	return err
}

func IsModelNameDuplicated(id int, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	var cnt int64
	err := DB.Model(&Model{}).Where("model_name = ? AND id <> ?", name, id).Count(&cnt).Error
	return cnt > 0, err
}

func (mi *Model) Update() error {
	return mi.UpdateWithMetadataPresence(nil)
}

// UpdateWithMetadataPresence preserves catalog facts omitted by management
// clients. Explicit null/empty/false values retain the existing clear/set
// contract; nil presence retains the full-record Update behavior for callers.
func (mi *Model) UpdateWithMetadataPresence(present map[string]common.RawMessage) error {
	normalized, err := mi.DisplayCategories.Normalize()
	if err != nil {
		return err
	}
	mi.DisplayCategories = normalized
	err = metadataTransaction(func(tx *gorm.DB) error {
		if err := validateModelVendor(tx, mi.VendorID); err != nil {
			return err
		}
		fields := []string{"model_name", "description", "icon", "tags", "vendor_id", "endpoints", "status", "sync_official", "name_rule", "updated_time", "context_length", "max_output_tokens", "knowledge_cutoff", "release_date", "parameter_count", "input_modalities", "output_modalities", "capabilities", "bonus_eligible"}
		if present != nil || mi.DisplayCategories == nil {
			// The metadata mutation lock covers this read and update, including
			// concurrent official syncs; never write a stale pre-lock snapshot.
			var saved Model
			if err := tx.First(&saved, mi.Id).Error; err != nil {
				return err
			}
			if mi.DisplayCategories == nil {
				mi.DisplayCategories = saved.DisplayCategories
			} else {
				fields = append(fields, "display_categories")
			}
			if present != nil {
				keys := make(map[string]bool, len(present))
				for key := range present {
					keys[strings.ToLower(key)] = true
				}
				if !keys["context_length"] {
					mi.ContextLength = saved.ContextLength
				}
				if !keys["max_output_tokens"] {
					mi.MaxOutputTokens = saved.MaxOutputTokens
				}
				if !keys["knowledge_cutoff"] {
					mi.KnowledgeCutoff = saved.KnowledgeCutoff
				}
				if !keys["release_date"] {
					mi.ReleaseDate = saved.ReleaseDate
				}
				if !keys["parameter_count"] {
					mi.ParameterCount = saved.ParameterCount
				}
				if !keys["input_modalities"] {
					mi.InputModalities = saved.InputModalities
				}
				if !keys["output_modalities"] {
					mi.OutputModalities = saved.OutputModalities
				}
				if !keys["capabilities"] {
					mi.Capabilities = saved.Capabilities
				}
				if !keys["bonus_eligible"] {
					mi.BonusEligible = saved.BonusEligible
				}
			}
		} else {
			fields = append(fields, "display_categories")
		}
		mi.UpdatedTime = common.GetTimestamp()
		return tx.Model(&Model{}).Where("id = ?", mi.Id).
			Select(fields).Updates(mi).Error
	})
	// A transaction error can be a lost COMMIT acknowledgement. Cache eviction
	// is safe even after rollback; retaining a possibly revoked grant is not.
	InvalidatePricingCache()
	InvalidateModelBonusEligibleCache()
	return err
}

// ParseModelMetadataArray 将 models 表中的 JSON 数组字符串解析为字符串切片。
// 空值、null 或无效存量值安全降级为空数组，保证 /api/pricing 始终输出 JSON 数组。
func ParseModelMetadataArray(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var items []string
	if err := common.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	if items == nil {
		return []string{}
	}
	return items
}

func (mi *Model) Delete() error {
	_, err := DeleteModelMetadata([]int{mi.Id}, false, false)
	return err
}

type ModelDeleteResult struct {
	DeletedCount    int `json:"deleted_count"`
	UpdatedChannels int `json:"updated_channels"`
}

// DeleteModelMetadata optionally removes exact model names from every channel.
// Channel removal requires exact-match metadata records. Pricing removal
// clears the selected names without expanding metadata matching rules.
func DeleteModelMetadata(ids []int, removeFromChannels, removePricing bool) (ModelDeleteResult, error) {
	result := ModelDeleteResult{}
	if len(ids) == 0 || len(ids) > 1000 {
		return result, errors.New("select between 1 and 1000 models")
	}
	selected := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return result, errors.New("invalid model ID")
		}
		selected[id] = struct{}{}
	}
	modelIDs := make([]int, 0, len(selected))
	for id := range selected {
		modelIDs = append(modelIDs, id)
	}
	sort.Ints(modelIDs)
	names := make(map[string]struct{}, len(modelIDs))
	deleteRecords := func(tx *gorm.DB) error {
		var records []Model
		if err := lockForUpdate(tx).Where("id IN ?", modelIDs).Order("id").Find(&records).Error; err != nil {
			return err
		}
		if len(records) != len(modelIDs) {
			return errors.New("selected models changed; reload before deleting")
		}
		for _, record := range records {
			if removeFromChannels && record.NameRule != NameRuleExact {
				return errors.New("only exact-match models can be removed from channels")
			}
			names[record.ModelName] = struct{}{}
		}
		if removeFromChannels {
			var channels []Channel
			// Read only routing fields. Lock channels in a consistent order, then
			// update models and abilities in the same transaction as metadata.
			if err := lockForUpdate(tx).Select("id", "models", "status", "group", "priority", "weight", "tag").Order("id").Find(&channels).Error; err != nil {
				return err
			}
			for _, channel := range channels {
				models := channel.GetModels()
				remaining := make([]string, 0, len(models))
				for _, name := range models {
					if _, remove := names[strings.TrimSpace(name)]; !remove {
						remaining = append(remaining, name)
					}
				}
				if len(remaining) == len(models) {
					continue
				}
				channel.Models = strings.Join(remaining, ",")
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Update("models", channel.Models).Error; err != nil {
					return err
				}
				if err := channel.UpdateAbilities(tx); err != nil {
					return err
				}
				result.UpdatedChannels++
			}
		}
		if err := tx.Where("id IN ?", modelIDs).Delete(&Model{}).Error; err != nil {
			return err
		}
		result.DeletedCount = len(records)
		return nil
	}
	var err error
	if removePricing {
		// Use the pricing mutation path so both option persistence and runtime
		// publication stay serialized with ordinary pricing saves. All database
		// writes share one transaction; runtime prices publish only after commit.
		metadataMutationMu.Lock()
		defer metadataMutationMu.Unlock()
		err = mutateModelPricingOptions(func(tx *gorm.DB, values map[string]map[string]any) error {
			if err := lockMetadataMutation(tx); err != nil {
				return err
			}
			if err := deleteRecords(tx); err != nil {
				return err
			}
			for _, entries := range values {
				for name := range names {
					delete(entries, name)
				}
			}
			return nil
		})
	} else {
		err = metadataTransaction(deleteRecords)
	}
	// Either transaction may have committed before its acknowledgement failed.
	InvalidatePricingCache()
	InvalidateModelBonusEligibleCache()
	if err != nil {
		return ModelDeleteResult{}, err
	}
	if removePricing {
		// The other path bumps in metadataTransaction.
		BumpSyncTopic(SyncTopicModels)
	}
	if result.UpdatedChannels > 0 {
		InitChannelCache()
		BumpSyncTopic(SyncTopicChannels)
	}
	RefreshPricing()
	return result, nil
}

func GetVendorModelCounts() (map[int64]int64, error) {
	var stats []struct {
		VendorID int64
		Count    int64
	}
	if err := DB.Model(&Model{}).
		Select("vendor_id as vendor_id, count(*) as count").
		Group("vendor_id").
		Scan(&stats).Error; err != nil {
		return nil, err
	}
	m := make(map[int64]int64, len(stats))
	for _, s := range stats {
		m[s.VendorID] = s.Count
	}
	return m, nil
}

func GetAllModels(offset int, limit int) ([]*Model, error) {
	models, _, err := SearchModels("", "", "", "", offset, limit)
	return models, err
}

// ModelConnection describes an enabled route independently of catalog visibility or price.
type ModelConnection struct {
	AbilityWithChannel
	ChannelName string `json:"channel_name"`
}

func GetModelConnections() ([]ModelConnection, error) {
	var connections []ModelConnection
	err := DB.Table("abilities").
		Select("abilities.*, channels.type as channel_type, channels.name as channel_name").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).
		Order("abilities.model, abilities.channel_id").
		Scan(&connections).Error
	return connections, err
}

func normalizeLookupValues(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

// PreferredModelOwner contains public discovery metadata only. The deterministic
// representative is not a promise about weighted routing or request failover.
type PreferredModelOwner struct {
	ChannelType  int
	ModelOwnedBy string
}

func GetPreferredModelOwnerChannelTypes(modelNames []string, groups []string) (map[string]int, error) {
	owners, err := lookupPreferredModelOwners(modelNames, groups)
	result := make(map[string]int, len(owners))
	for name, owner := range owners {
		result[name] = owner.ChannelType
	}
	return result, err
}

// GetPreferredModelOwners is scoped to the caller's visible groups. An empty
// scope must never turn a public discovery query into a global channel lookup.
func GetPreferredModelOwners(modelNames []string, groups []string) (map[string]PreferredModelOwner, error) {
	groups = normalizeLookupValues(groups)
	if len(groups) == 0 {
		return map[string]PreferredModelOwner{}, nil
	}
	return lookupPreferredModelOwners(modelNames, groups)
}

func lookupPreferredModelOwners(modelNames []string, groups []string) (map[string]PreferredModelOwner, error) {
	result := make(map[string]PreferredModelOwner)
	modelNames = normalizeLookupValues(modelNames)
	if len(modelNames) == 0 {
		return result, nil
	}

	type row struct {
		Model          string
		ChannelType    int
		ChannelSetting *string
	}
	var rows []row

	query := DB.Table("abilities").
		Select("abilities.model as model, channels.type as channel_type, channels.setting as channel_setting").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.model IN ? AND abilities.enabled = ? AND channels.status = ?", modelNames, true, common.ChannelStatusEnabled).
		Order("COALESCE(abilities.priority, 0) DESC").
		Order("abilities.weight DESC").
		Order("abilities.channel_id ASC")

	groups = normalizeLookupValues(groups)
	if len(groups) > 0 {
		query = query.Where("abilities."+commonGroupCol+" IN ?", groups)
	}

	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, r := range rows {
		if _, ok := result[r.Model]; ok {
			continue
		}
		owner := PreferredModelOwner{ChannelType: r.ChannelType}
		// Decode locally: Channel.GetSetting repairs malformed settings by writing
		// to the database, which is not appropriate in a public read endpoint.
		if r.ChannelSetting != nil {
			var setting dto.ChannelSettings
			if err := common.UnmarshalJsonStr(*r.ChannelSetting, &setting); err == nil && setting.ValidateModelOwnedBy() == nil {
				owner.ModelOwnedBy = strings.TrimSpace(setting.ModelOwnedBy)
			}
		}
		result[r.Model] = owner
	}
	return result, nil
}

func SearchModels(keyword string, vendor string, status string, syncOfficial string, offset int, limit int) ([]*Model, int64, error) {
	var models []*Model
	db := DB.Model(&Model{})
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("model_name LIKE ? OR description LIKE ? OR tags LIKE ?", like, like, like)
	}
	if vendor != "" {
		if vid, err := strconv.Atoi(vendor); err == nil {
			db = db.Where("models.vendor_id = ?", vid)
		} else {
			db = db.Joins("JOIN vendors ON vendors.id = models.vendor_id").Where("vendors.name LIKE ?", "%"+vendor+"%")
		}
	}
	if statusValue, ok := parseModelStatusFilter(status); ok {
		db = db.Where("models.status = ?", statusValue)
	}
	if syncValue, ok := parseModelSyncFilter(syncOfficial); ok {
		db = db.Where("models.sync_official = ?", syncValue)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := db.Order("models.id DESC").Offset(offset).Limit(limit).Find(&models).Error; err != nil {
		return nil, 0, err
	}
	return models, total, nil
}

// parseModelStatusFilter maps UI/API status values to the models.status column.
// Returns ok=false when no status filter should be applied.
func parseModelStatusFilter(status string) (value int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "all":
		return 0, false
	case "enabled", "1":
		return 1, true
	case "disabled", "0":
		return 0, true
	default:
		n, err := strconv.Atoi(status)
		if err != nil {
			return 0, false
		}
		return n, true
	}
}

// parseModelSyncFilter maps UI/API sync values to the models.sync_official column.
// Returns ok=false when no sync filter should be applied.
func parseModelSyncFilter(syncOfficial string) (value int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(syncOfficial)) {
	case "", "all":
		return 0, false
	case "yes", "1":
		return 1, true
	case "no", "0":
		return 0, true
	default:
		n, err := strconv.Atoi(syncOfficial)
		if err != nil {
			return 0, false
		}
		return n, true
	}
}
