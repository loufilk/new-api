package controller

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/ai360"
	"github.com/QuantumNous/new-api/relay/channel/lingyiwanwu"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/moonshot"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// https://platform.openai.com/docs/api-reference/models/list

var openAIModels []dto.OpenAIModels

const catalogueCreated = 1626777600

var catalogueCreatedAt = time.Unix(catalogueCreated, 0).UTC().Format(time.RFC3339)
var channelId2Models map[int][]string

func init() {
	add := func(owner string, names []string) {
		for _, name := range names {
			openAIModels = append(openAIModels, dto.OpenAIModels{Id: name, Object: "model", Created: catalogueCreated, OwnedBy: owner})
		}
	}
	for i := range constant.APITypeDummy {
		if i != constant.APITypeAIProxyLibrary {
			adaptor := relay.GetAdaptor(i)
			add(adaptor.GetChannelName(), adaptor.GetModelList())
		}
	}
	add(ai360.ChannelName, ai360.ModelList)
	add(moonshot.ChannelName, moonshot.ModelList)
	add(lingyiwanwu.ChannelName, lingyiwanwu.ModelList)
	add(minimax.ChannelName, minimax.ModelList)
	add("midjourney", slices.Collect(maps.Keys(constant.MidjourneyModel2Action)))
	channelId2Models = make(map[int][]string)
	for i := 1; i <= constant.ChannelTypeDummy; i++ {
		apiType, success := common.ChannelType2APIType(i)
		if !success || apiType == constant.APITypeAIProxyLibrary {
			if models := channelTypePluginModels(i); len(models) > 0 {
				channelId2Models[i] = models
			}
			continue
		}
		meta := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: i,
		}}
		adaptor := relay.GetAdaptor(apiType)
		adaptor.Init(meta)
		channelId2Models[i] = adaptor.GetModelList()
		if len(channelId2Models[i]) == 0 {
			if models := channelTypePluginModels(i); len(models) > 0 {
				channelId2Models[i] = models
			}
		}
	}
	openAIModels = lo.UniqBy(openAIModels, func(m dto.OpenAIModels) string {
		return m.Id
	})
}

// channelTypePluginModels lists the models of every plugin declaring a
// built-in channel type, each once, in plugin key order.
func channelTypePluginModels(channelType int) []string {
	return pluginCatalogUniqueModelNames(jsplugin.DefaultRegistry.PluginsByChannelType(channelType))
}

func pluginCatalogUniqueModelNames(plugins []*jsplugin.LoadedPlugin) []string {
	// Budget all occurrences rather than distinct names: a duplicate-heavy
	// catalog would otherwise perform an unbounded number of linear scans.
	remaining := 16
	for _, plugin := range plugins {
		remaining -= len(plugin.Meta.Models)
		if remaining < 0 {
			return pluginCatalogUniqueModelNamesBySet(plugins)
		}
	}

	var models []string
	for _, plugin := range plugins {
		for _, name := range plugin.Meta.Models {
			if !slices.Contains(models, name) {
				models = append(models, name)
			}
		}
	}
	return models
}

func pluginCatalogUniqueModelNamesBySet(plugins []*jsplugin.LoadedPlugin) []string {
	var models []string
	seen := make(map[string]struct{})
	for _, plugin := range plugins {
		for _, name := range plugin.Meta.Models {
			if _, exists := seen[name]; !exists {
				seen[name] = struct{}{}
				models = append(models, name)
			}
		}
	}
	return models
}

// buildOpenAIModel never uses provider/channel ownership on a public endpoint.
// The static catalog still serves the authenticated administration UI.
func buildOpenAIModel(modelName string) dto.OpenAIModels {
	return dto.OpenAIModels{Id: modelName, Object: "model", Created: catalogueCreated,
		OwnedBy: setting.GetPublicModelOwnedBy(), SupportedEndpointTypes: model.GetModelSupportEndpointTypes(modelName)}
}

func anthropicModel(name string) dto.AnthropicModel {
	return dto.AnthropicModel{ID: name, DisplayName: name, CreatedAt: catalogueCreatedAt, Type: "model"}
}

type modelListGroups struct {
	userGroup   string
	tokenGroup  string
	ownerGroups []string
}

func getModelListGroups(c *gin.Context) (modelListGroups, error) {
	tokenGroup := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if userGroup == "" && (tokenGroup == "" || tokenGroup == "auto") {
		var err error
		userGroup, err = model.GetUserGroup(c.GetInt("id"), false)
		if err != nil {
			return modelListGroups{}, err
		}
	}

	if tokenGroup == "auto" {
		return modelListGroups{
			userGroup:   userGroup,
			tokenGroup:  tokenGroup,
			ownerGroups: service.GetRequestAutoGroups(c, userGroup),
		}, nil
	}

	group := userGroup
	if tokenGroup != "" {
		group = tokenGroup
	}
	var ownerGroups []string
	if !model.IsExclusiveGroup(group) {
		ownerGroups = []string{group}
	} else {
		err := service.ValidateTokenGroupForUser(c.Request.Context(), c.GetInt("id"), userGroup, tokenGroup)
		if err == nil {
			ownerGroups = []string{group}
		} else if !errors.Is(err, service.ErrTokenGroupForbidden) && !errors.Is(err, service.ErrTokenGroupDeprecated) {
			return modelListGroups{}, err
		}
	}
	return modelListGroups{userGroup: userGroup, tokenGroup: tokenGroup, ownerGroups: ownerGroups}, nil
}

func visibleModelNames(c *gin.Context, exactModel *string) (names []string, resultErr error) {
	guard, err := model.BeginRequestGroupConfigRead(c)
	if err != nil {
		return nil, model.ErrGroupConfigChanged
	}
	defer func() {
		if err := guard.Finish(); err != nil {
			names, resultErr = nil, model.ErrGroupConfigChanged
		}
	}()

	acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
	if !acceptUnsetRatioModel {
		userId := c.GetInt("id")
		if userId > 0 {
			userSettings, _ := model.GetUserSetting(userId, false)
			if userSettings.AcceptUnsetRatioModel {
				acceptUnsetRatioModel = true
			}
		}
	}

	userModelNames := make([]string, 0)
	groups, err := getModelListGroups(c)
	if err != nil {
		return nil, err
	}
	ownerGroups := groups.ownerGroups
	modelLimitEnable := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
	var tokenModelLimit map[string]bool
	if modelLimitEnable {
		s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
		if ok {
			tokenModelLimit, _ = s.(map[string]bool)
		}
		if tokenModelLimit == nil {
			tokenModelLimit = map[string]bool{}
		}
	}
	// Share the live-channel capability predicate used by token model previews.
	// This is a model inventory, not a promise that every protocol can use it.
	abilities, err := model.FindLiveModelAbilities(c.Request.Context(), ownerGroups, exactModel)
	if err != nil {
		return nil, err
	}
	modelsByGroup := make(map[string][]string)
	for _, ability := range abilities {
		modelsByGroup[ability.Group] = append(modelsByGroup[ability.Group], ability.Model)
	}
	seen := make(map[string]bool)
	for _, group := range ownerGroups {
		for _, modelName := range modelsByGroup[group] {
			if seen[modelName] {
				continue
			}
			seen[modelName] = true
			if modelLimitEnable {
				matchingName := ratio_setting.RoutingMatchModelName(modelName)
				if !tokenModelLimit[modelName] && !tokenModelLimit[matchingName] {
					continue
				}
			}
			if !acceptUnsetRatioModel && !helper.HasModelBillingConfig(modelName) {
				continue
			}
			userModelNames = append(userModelNames, modelName)
		}
	}

	return userModelNames, nil
}

func ListModels(c *gin.Context, modelType int) {
	userModelNames, err := visibleModelNames(c, nil)
	if errors.Is(err, model.ErrGroupConfigChanged) {
		groupConfigReadFailure(c)
		return
	}
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "get user group failed"})
		return
	}

	switch modelType {
	case constant.ChannelTypeAnthropic:
		useranthropicModels := make([]dto.AnthropicModel, len(userModelNames))
		for i, name := range userModelNames {
			useranthropicModels[i] = anthropicModel(name)
		}
		firstID := ""
		lastID := ""
		if len(useranthropicModels) > 0 {
			firstID = useranthropicModels[0].ID
			lastID = useranthropicModels[len(useranthropicModels)-1].ID
		}
		c.JSON(200, gin.H{
			"data":     useranthropicModels,
			"first_id": firstID,
			"has_more": false,
			"last_id":  lastID,
		})
	case constant.ChannelTypeGemini:
		userGeminiModels := make([]dto.GeminiModel, len(userModelNames))
		for i, name := range userModelNames {
			userGeminiModels[i] = dto.GeminiModel{Name: name, DisplayName: name}
		}
		c.JSON(200, gin.H{
			"models":        userGeminiModels,
			"nextPageToken": nil,
		})
	default:
		userOpenAiModels := make([]dto.OpenAIModels, 0, len(userModelNames))
		for _, modelName := range userModelNames {
			userOpenAiModels = append(userOpenAiModels, buildOpenAIModel(modelName))
		}

		c.JSON(200, gin.H{
			"success": true,
			"data":    userOpenAiModels,
			"object":  "list",
		})
	}
}

func ChannelListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    openAIModels,
	})
}

func DashboardListModels(c *gin.Context) {
	guard, ok := beginControllerGroupConfigRead(c)
	if !ok {
		return
	}
	defer guard.Close()
	modelsByChannel := make(map[int][]string, len(channelId2Models))
	for channelType, models := range channelId2Models {
		modelsByChannel[channelType] = append([]string(nil), models...)
	}
	for channelType := 1; channelType <= constant.ChannelTypeDummy; channelType++ {
		if models := channelTypePluginModels(channelType); len(models) > 0 {
			modelsByChannel[channelType] = models
		}
	}
	if !finishControllerGroupConfigRead(c, guard) {
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"data":    modelsByChannel,
	})
}

func EnabledListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    model.GetEnabledModels(),
	})
}

func RetrieveModel(c *gin.Context, modelType int) {
	modelID := c.Param("model")
	visible, err := visibleModelNames(c, &modelID)
	if errors.Is(err, model.ErrGroupConfigChanged) {
		groupConfigReadFailure(c)
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": types.OpenAIError{
			Message: "Failed to resolve available models", Type: "api_error", Code: "model_lookup_failed",
		}})
		return
	}
	if !slices.Contains(visible, modelID) {
		c.JSON(http.StatusNotFound, gin.H{"error": types.OpenAIError{
			Message: fmt.Sprintf("The model '%s' does not exist", modelID),
			Type:    "invalid_request_error", Param: "model", Code: "model_not_found",
		}})
		return
	}
	switch modelType {
	case constant.ChannelTypeAnthropic:
		c.JSON(http.StatusOK, anthropicModel(modelID))
	case constant.ChannelTypeGemini:
		c.JSON(http.StatusOK, dto.GeminiModel{Name: modelID, DisplayName: modelID})
	default:
		c.JSON(http.StatusOK, buildOpenAIModel(modelID))
	}
}
