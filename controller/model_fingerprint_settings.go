package controller

import (
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

type fingerprintSettingsCatalogue struct {
	Groups        []string            `json:"groups"`
	ModelsByGroup map[string][]string `json:"models_by_group"`
}

// Users select a group and model. Channel priority, weight and availability are
// resolved by the ordinary request router when a run starts.
func fingerprintSiteCatalogue() (fingerprintSettingsCatalogue, error) {
	result := fingerprintSettingsCatalogue{Groups: []string{}, ModelsByGroup: map[string][]string{}}
	for group := range ratio_setting.GetGroupRatioCopy() {
		if group != "auto" && group != "" {
			result.Groups = append(result.Groups, group)
			result.ModelsByGroup[group] = []string{}
		}
	}
	slices.Sort(result.Groups)
	abilities, err := model.GetEnabledAbilitiesWithChannelsForGroups(result.Groups)
	if err != nil {
		return result, err
	}
	result.addModels(abilities)
	return result, nil
}

func (result *fingerprintSettingsCatalogue) addModels(abilities []model.AbilityWithChannel) {
	byGroup := make(map[string]map[string]struct{}, len(result.Groups))
	for i := range abilities {
		ability := &abilities[i]
		models := byGroup[ability.Group]
		if models == nil {
			models = make(map[string]struct{})
			byGroup[ability.Group] = models
		}
		models[ability.Model] = struct{}{}
	}
	for group, models := range byGroup {
		result.ModelsByGroup[group] = slices.Sorted(maps.Keys(models))
	}
}

func GetModelFingerprintSettings(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	config, err := model.GetModelFingerprintSiteConfig(c.Request.Context())
	if err != nil {
		modelTestError(c, 503, "model_test_settings_unavailable")
		return
	}
	catalogue, err := fingerprintSiteCatalogue()
	if err != nil {
		modelTestError(c, 503, "catalogue_unavailable")
		return
	}
	for i := range config.Targets {
		config.Targets[i].ChannelID = 0
	}
	body, err := common.Marshal(config)
	if err != nil {
		modelTestError(c, 503, "model_test_settings_unavailable")
		return
	}
	values := gin.H{}
	if err = common.Unmarshal(body, &values); err != nil {
		modelTestError(c, 503, "model_test_settings_unavailable")
		return
	}
	values["catalogue"] = catalogue
	values["engine_ready"] = modelFingerprintScorer.ready() == nil
	values["default_model_filter"] = "gpt"
	common.ApiSuccess(c, values)
}

func UpdateModelFingerprintSettings(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	var request struct {
		Enabled           bool                               `json:"enabled"`
		Version           int64                              `json:"version"`
		ExpectedVersion   int64                              `json:"expected_version"`
		AutomaticEnabled  bool                               `json:"automatic_enabled"`
		DefaultPeriodSecs int64                              `json:"default_period_secs"`
		DailyBudgetQuota  int64                              `json:"daily_budget_quota"`
		Targets           []model.ModelFingerprintSiteTarget `json:"targets"`
	}
	if common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &request) != nil {
		modelTestError(c, 400, "invalid_selection")
		return
	}
	config := model.ModelFingerprintSiteConfig{Enabled: request.Enabled, AutomaticEnabled: request.AutomaticEnabled, DefaultPeriodSecs: request.DefaultPeriodSecs, DailyBudgetQuota: request.DailyBudgetQuota, Targets: request.Targets}
	if err := model.ValidateModelFingerprintSiteConfig(&config); err != nil {
		modelTestError(c, 400, "invalid_selection")
		return
	}
	guard, ok := beginControllerGroupConfigRead(c)
	if !ok {
		return
	}
	defer guard.Close()
	// Disabling a target or the whole feature must remain possible after its
	// channel or group disappears. Only newly active work requires a live route.
	if targets := config.EnabledTargets(); len(targets) > 0 {
		catalogue, err := fingerprintSiteCatalogue()
		if err != nil {
			modelTestError(c, 503, "catalogue_unavailable")
			return
		}
		for _, target := range targets {
			if _, ok := slices.BinarySearch(catalogue.ModelsByGroup[target.Group], target.Model); !ok {
				modelTestError(c, 400, "model_or_group_unavailable")
				return
			}
		}
	}
	if request.AutomaticEnabled && (!request.Enabled || modelFingerprintScorer.ready() != nil) {
		modelTestError(c, 400, "fingerprint_unavailable")
		return
	}
	if !finishControllerGroupConfigRead(c, guard) {
		return
	}
	_, err := model.UpdateModelFingerprintSiteConfig(c.Request.Context(), request.ExpectedVersion, identity.UserID, config)
	if errors.Is(err, model.ErrFingerprintSiteConflict) || errors.Is(err, model.ErrGroupReferenceRenamed) {
		modelTestError(c, 409, "configuration_changed")
		return
	}
	if err != nil {
		modelTestError(c, 503, "model_test_settings_unavailable")
		return
	}
	GetModelFingerprintSettings(c)
}

func GetSiteModelFingerprints(c *gin.Context) {
	config, err := model.GetModelFingerprintSiteConfig(c.Request.Context())
	if err != nil {
		modelTestError(c, 503, "model_test_settings_unavailable")
		return
	}
	runs, userRuns, err := model.ListModelFingerprintCurrentRuns(c.Request.Context(), config.EnabledTargets())
	if err != nil {
		modelTestError(c, 503, "history_unavailable")
		return
	}
	targets := make([]gin.H, 0, len(config.Targets))
	for _, target := range config.EnabledTargets() {
		period := target.PeriodSecs
		if period == 0 {
			period = config.DefaultPeriodSecs
		}
		targets = append(targets, gin.H{"id": target.ID, "group": target.Group, "model": target.Model, "enabled": target.Enabled, "period_secs": period})
	}
	common.ApiSuccess(c, gin.H{"items": runs, "user_items": userRuns, "targets": targets, "automatic_enabled": false, "enabled": false})
}
