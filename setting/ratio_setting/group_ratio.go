package ratio_setting

import (
	"encoding/json"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/types"
)

var defaultGroupRatio = map[string]float64{
	"default": 1,
	"vip":     1,
	"svip":    1,
}

var defaultGroupGroupRatio = map[string]map[string]float64{
	"vip": {
		"edit_this": 0.9,
	},
}

var defaultGroupSpecialUsableGroup = map[string]map[string]string{}

type GroupRatioSetting struct {
	GroupRatio              *types.RWMap[string, float64]            `json:"group_ratio"`
	GroupGroupRatio         *types.RWMap[string, map[string]float64] `json:"group_group_ratio"`
	GroupSpecialUsableGroup *types.RWMap[string, map[string]string]  `json:"group_special_usable_group"`
}

var groupRatioSetting GroupRatioSetting

func init() {
	groupSpecialUsableGroup := types.NewRWMap[string, map[string]string]()
	groupSpecialUsableGroup.AddAll(defaultGroupSpecialUsableGroup)

	groupRatioMap := types.NewRWMap[string, float64]()
	groupGroupRatioMap := types.NewRWMap[string, map[string]float64]()
	groupRatioMap.AddAll(defaultGroupRatio)
	groupGroupRatioMap.AddAll(defaultGroupGroupRatio)

	groupRatioSetting = GroupRatioSetting{
		GroupSpecialUsableGroup: groupSpecialUsableGroup,
		GroupRatio:              groupRatioMap,
		GroupGroupRatio:         groupGroupRatioMap,
	}

	config.GlobalConfig.Register("group_ratio_setting", &groupRatioSetting)
}

// The registry replaces pointer fields together under its write lock. Copy
// just the handles under the matching lock; RWMap protects each map. Never
// keep a second set of package globals bound to the original defaults.
func groupRatioSnapshot() GroupRatioSetting {
	s := config.Snapshot(config.GlobalConfig, &groupRatioSetting, func(current *GroupRatioSetting) GroupRatioSetting {
		return *current
	})
	// A legacy null pointer must not turn a read into an unsynchronized write.
	if s.GroupRatio == nil {
		s.GroupRatio = types.NewRWMap[string, float64]()
	}
	if s.GroupGroupRatio == nil {
		s.GroupGroupRatio = types.NewRWMap[string, map[string]float64]()
	}
	if s.GroupSpecialUsableGroup == nil {
		s.GroupSpecialUsableGroup = types.NewRWMap[string, map[string]string]()
	}
	return s
}

func GetGroupRatioSetting() *GroupRatioSetting {
	s := groupRatioSnapshot()
	return &s
}

func GetGroupRatioCopy() map[string]float64 {
	return groupRatioSnapshot().GroupRatio.ReadAll()
}

func ContainsGroupRatio(name string) bool {
	_, ok := groupRatioSnapshot().GroupRatio.Get(name)
	return ok
}

func GroupRatio2JSONString() string {
	return groupRatioSnapshot().GroupRatio.MarshalJSONString()
}

func UpdateGroupRatioByJSONString(jsonStr string) error {
	return UpdateGroupRatioSettings(map[string]string{"group_ratio": jsonStr})
}

func GetGroupRatio(name string) float64 {
	ratio, ok := groupRatioSnapshot().GroupRatio.Get(name)
	if !ok {
		common.SysLog(common.LogText("group ratio not found: %s", name))
		return 1
	}
	return ratio
}

func GetGroupGroupRatio(userGroup, usingGroup string) (float64, bool) {
	gp, ok := groupRatioSnapshot().GroupGroupRatio.Get(userGroup)
	if !ok {
		return -1, false
	}
	ratio, ok := gp[usingGroup]
	if !ok {
		return -1, false
	}
	return ratio, true
}

func GroupGroupRatio2JSONString() string {
	return groupRatioSnapshot().GroupGroupRatio.MarshalJSONString()
}

func UpdateGroupGroupRatioByJSONString(jsonStr string) error {
	return UpdateGroupRatioSettings(map[string]string{"group_group_ratio": jsonStr})
}

// UpdateGroupRatioSettings publishes only the supplied fields. The manager
// decodes them into detached storage before swapping any live pointer.
func UpdateGroupRatioSettings(fields map[string]string) error {
	if raw, ok := fields["group_ratio"]; ok {
		if err := CheckGroupRatio(raw); err != nil {
			return err
		}
	}
	if raw, ok := fields["group_group_ratio"]; ok {
		if err := CheckGroupGroupRatio(raw); err != nil {
			return err
		}
	}
	handled, err := config.GlobalConfig.Update("group_ratio_setting", fields)
	if !handled {
		return errors.New("group ratio settings are not registered")
	}
	return err
}

// Decode through pointers: JSON null must not become a free rate.
func CheckGroupRatio(jsonStr string) error {
	var ratios map[string]*float64
	if err := json.Unmarshal([]byte(jsonStr), &ratios); err != nil {
		return err
	}
	return checkGroupRates(ratios)
}

func CheckGroupGroupRatio(jsonStr string) error {
	var groups map[string]map[string]*float64
	if err := json.Unmarshal([]byte(jsonStr), &groups); err != nil {
		return err
	}
	if groups == nil {
		return errors.New("group overrides must be an object")
	}
	for _, ratios := range groups {
		if err := checkGroupRates(ratios); err != nil {
			return err
		}
	}
	return nil
}

func checkGroupRates(ratios map[string]*float64) error {
	if ratios == nil {
		return errors.New("group ratios must be an object")
	}
	for name, ratio := range ratios {
		if ratio == nil || *ratio < 0 {
			return errors.New("group ratio must be not less than 0: " + name)
		}
	}
	return nil
}
