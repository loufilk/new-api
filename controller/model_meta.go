package controller

import (
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

// GetAllModelsMeta 获取模型列表（分页）
func GetAllModelsMeta(c *gin.Context) {
	listModelsMeta(c, "", "")
}

// SearchModelsMeta 搜索模型列表
func SearchModelsMeta(c *gin.Context) {
	listModelsMeta(c, c.Query("keyword"), c.Query("vendor"))
}

func listModelsMeta(c *gin.Context, keyword, vendor string) {
	squareState := model.ModelSquareState(c.Query("square_state"))
	switch squareState {
	case "", model.ModelSquareVisible, model.ModelSquareUnavailable, model.ModelSquareHidden, model.ModelSquarePartial:
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid model square state"})
		return
	}

	pageInfo := common.GetPageQuery(c)
	offset, limit := pageInfo.GetStartIdx(), pageInfo.GetPageSize()
	if squareState != "" {
		for _, key := range []string{"p", "page_size", "ps", "size"} {
			if n, _ := strconv.Atoi(c.Query(key)); n < 0 {
				c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid pagination"})
				return
			}
		}
		// Visibility depends on live channels and metadata rules. Filter the
		// candidate set by visibility before counting and paginating the results.
		offset, limit = 0, -1
	}
	search := model.SearchModels
	if c.Query("include_channel_models") == "true" {
		search = model.SearchModelsWithChannels
	}
	modelsMeta, total, err := search(keyword, vendor, c.Query("status"), c.Query("sync_official"), offset, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	directory, err := loadModelDirectory(modelsMeta)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if squareState != "" {
		filtered := slices.DeleteFunc(modelsMeta, func(row *model.Model) bool { return row.SquareState != squareState })
		total = int64(len(filtered))
		modelsMeta = filtered[min(pageInfo.GetStartIdx(), len(filtered)):min(pageInfo.GetEndIdx(), len(filtered))]
	}
	directory.enrich(modelsMeta)

	vendorCounts, _ := model.GetVendorModelCounts()
	common.ApiSuccess(c, gin.H{
		"items":         modelsMeta,
		"total":         total,
		"page":          pageInfo.GetPage(),
		"page_size":     pageInfo.GetPageSize(),
		"vendor_counts": vendorCounts,
	})
}

// GetModelMeta 根据 ID 获取单条模型信息
func GetModelMeta(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var m model.Model
	if err := model.DB.First(&m, id).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if err := enrichModels([]*model.Model{&m}); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, &m)
}

// CreateModelMeta 新建模型
func CreateModelMeta(c *gin.Context) {
	var m model.Model
	if err := c.ShouldBindJSON(&m); err != nil {
		common.ApiError(c, err)
		return
	}
	if m.ModelName == "" {
		common.ApiErrorT(c, "Model name cannot be empty")
		return
	}
	if err := model.ValidateMetadataValues(model.MetadataValues{Endpoints: m.Endpoints, Status: m.Status, NameRule: m.NameRule}); err != nil {
		common.ApiError(c, err)
		return
	}
	// 名称冲突检查
	if dup, err := model.IsModelNameDuplicated(0, m.ModelName); err != nil {
		common.ApiError(c, err)
		return
	} else if dup {
		common.ApiErrorT(c, "Model name already exists")
		return
	}

	if err := m.Insert(); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RefreshPricing()
	m.HasMetadata = m.Id > 0
	common.ApiSuccess(c, &m)
}

// UpdateModelMeta 更新模型
func UpdateModelMeta(c *gin.Context) {
	statusOnly := c.Query("status_only") == "true"

	var m model.Model
	if err := c.ShouldBindBodyWith(&m, binding.JSON); err != nil {
		common.ApiError(c, err)
		return
	}
	var present map[string]common.RawMessage
	if err := c.ShouldBindBodyWith(&present, binding.JSON); err != nil {
		common.ApiError(c, err)
		return
	}
	if m.Id == 0 {
		common.ApiErrorT(c, "Missing model ID")
		return
	}

	if statusOnly {
		if m.Status != 0 && m.Status != 1 {
			common.ApiErrorMsg(c, "invalid catalog visibility")
			return
		}
		// 只更新状态，防止误清空其他字段
		result := model.DB.Model(&model.Model{}).Where("id = ?", m.Id).Update("status", m.Status)
		// Status changes can remove rule-matched eligibility even if the COMMIT
		// acknowledgement is lost. This does not change exact-name fallback.
		model.InvalidatePricingCache()
		model.InvalidateModelBonusEligibleCache()
		if result.Error != nil {
			common.ApiError(c, result.Error)
			return
		}
		if result.RowsAffected == 0 {
			// A missing/soft-deleted model is not a successful visibility change.
			// Some drivers report no affected rows for a valid idempotent update.
			var existing model.Model
			if err := model.DB.Select("id").First(&existing, m.Id).Error; err != nil {
				common.ApiError(c, err)
				return
			}
		}
		model.BumpSyncTopic(model.SyncTopicModels)
	} else {
		if strings.TrimSpace(m.ModelName) == "" {
			common.ApiErrorT(c, "Model name cannot be empty")
			return
		}
		if err := model.ValidateMetadataValues(model.MetadataValues{Endpoints: m.Endpoints, Status: m.Status, NameRule: m.NameRule}); err != nil {
			common.ApiError(c, err)
			return
		}
		// 名称冲突检查
		if dup, err := model.IsModelNameDuplicated(m.Id, m.ModelName); err != nil {
			common.ApiError(c, err)
			return
		} else if dup {
			common.ApiErrorT(c, "Model name already exists")
			return
		}

		if err := m.UpdateWithMetadataPresence(present); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	model.RefreshPricing()
	m.HasMetadata = m.Id > 0
	common.ApiSuccess(c, &m)
}

// DeleteModelMeta 删除模型
func DeleteModelMeta(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	removeFromChannels, err := strconv.ParseBool(c.DefaultQuery("remove_from_channels", "false"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	removePricing, err := strconv.ParseBool(c.DefaultQuery("remove_pricing", "false"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if removePricing && c.GetInt("role") != common.RoleRootUser {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "Model pricing is managed by a super administrator."})
		return
	}
	result, err := model.DeleteModelMetadata([]int{id}, removeFromChannels, removePricing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "model.delete", map[string]any{"model_ids": []int{id}, "remove_from_channels": removeFromChannels, "remove_pricing": removePricing, "updated_channels": result.UpdatedChannels})
	common.ApiSuccess(c, result)
}

func BatchDeleteModelMeta(c *gin.Context) {
	var request struct {
		ModelIDs           []int `json:"model_ids"`
		RemoveFromChannels bool  `json:"remove_from_channels"`
		RemovePricing      bool  `json:"remove_pricing"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	if request.RemovePricing && c.GetInt("role") != common.RoleRootUser {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "Model pricing is managed by a super administrator."})
		return
	}
	result, err := model.DeleteModelMetadata(request.ModelIDs, request.RemoveFromChannels, request.RemovePricing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "model.delete_batch", map[string]any{"model_ids": request.ModelIDs, "remove_from_channels": request.RemoveFromChannels, "remove_pricing": request.RemovePricing, "updated_channels": result.UpdatedChannels})
	common.ApiSuccess(c, result)
}

// matchingModelNames returns sorted concrete names, including only keys present
// in this source. Disabled channels can configure a model without a live route.
func matchingModelNames[V any](metadata *model.Model, source map[string]V) []string {
	if metadata.NameRule == model.NameRuleExact {
		if _, ok := source[metadata.ModelName]; ok {
			return []string{metadata.ModelName}
		}
		return nil
	}
	var matches []string
	for name := range source {
		if metadata.MatchesName(name) {
			matches = append(matches, name)
		}
	}
	slices.Sort(matches)
	return matches
}

type modelDirectory struct {
	configured  map[string][]int
	connections []model.ModelConnection
}

func loadModelDirectory(rows []*model.Model) (modelDirectory, error) {
	if len(rows) == 0 {
		return modelDirectory{}, nil
	}
	configured, err := model.GetConfiguredModelChannels()
	if err != nil {
		return modelDirectory{}, err
	}
	connections, err := model.GetModelConnections()
	if err != nil {
		return modelDirectory{}, err
	}
	return modelDirectory{configured: configured, connections: connections}, model.FillModelSquareStates(rows, configured, connections)
}

func enrichModels(rows []*model.Model) error {
	directory, err := loadModelDirectory(rows)
	if err == nil {
		directory.enrich(rows)
	}
	return err
}

// A filtered list determines visibility for all candidates, but formats channel
// and pricing details only for rows returned on the requested page.
func (directory modelDirectory) enrich(models []*model.Model) {
	if len(models) == 0 {
		return
	}
	routes := make(map[string][]*model.ModelConnection)
	for i := range directory.connections {
		c := &directory.connections[i]
		routes[c.Model] = append(routes[c.Model], c)
	}
	pricing := sync.OnceValue(model.GetPricingCatalogSnapshot)
	for _, metadata := range models {
		if metadata == nil {
			continue
		}
		metadata.HasMetadata = metadata.Id > 0
		metadata.PricingCandidates = nil
		metadata.MatchedModels = nil
		names := matchingModelNames(metadata, routes)
		if metadata.NameRule == model.NameRuleExact {
			metadata.ConfiguredChannelCount = len(directory.configured[metadata.ModelName])
		} else {
			metadata.PricingCandidates = matchingModelNames(metadata, directory.configured)
			ids := make(map[int]struct{})
			for _, name := range metadata.PricingCandidates {
				for _, id := range directory.configured[name] {
					ids[id] = struct{}{}
				}
			}
			metadata.ConfiguredChannelCount = len(ids)
			metadata.MatchedModels = names
			metadata.MatchedCount = len(names)
		}
		channels := make(map[int]model.BoundChannel)
		groups := make(map[string]bool)
		endpoints := make(map[string]bool)
		quotas := make(map[int]bool)
		for _, name := range names {
			for _, connection := range routes[name] {
				groups[connection.Group] = true
				channels[connection.ChannelId] = model.BoundChannel{Name: connection.ChannelName, Type: connection.ChannelType}
			}
			catalog := pricing()
			if name != "" {
				for _, endpoint := range catalog.EndpointsByModel[name] {
					endpoints[string(endpoint)] = true
				}
			}
			if quota, ok := catalog.QuotaByModel[name]; ok {
				quotas[quota] = true
			}
		}
		metadata.EnableGroups = slices.Sorted(maps.Keys(groups))
		metadata.SupportedEndpoints = slices.Sorted(maps.Keys(endpoints))
		metadata.QuotaTypes = slices.Sorted(maps.Keys(quotas))
		metadata.BoundChannels = slices.Collect(maps.Values(channels))
		sort.Slice(metadata.BoundChannels, func(i, j int) bool {
			a, b := metadata.BoundChannels[i], metadata.BoundChannels[j]
			if a.Name == b.Name {
				return a.Type < b.Type
			}
			return a.Name < b.Name
		})
	}
}
