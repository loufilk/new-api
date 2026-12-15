package ratio_setting

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

func preserveGroupRatioSnapshot(t *testing.T) {
	t.Helper()
	s := GetGroupRatioSetting()
	saved := map[string]string{
		"group_ratio":                s.GroupRatio.MarshalJSONString(),
		"group_group_ratio":          s.GroupGroupRatio.MarshalJSONString(),
		"group_special_usable_group": s.GroupSpecialUsableGroup.MarshalJSONString(),
	}
	t.Cleanup(func() {
		handled, err := config.GlobalConfig.Update("group_ratio_setting", saved)
		require.True(t, handled)
		require.NoError(t, err)
	})
}

func TestGroupRatioRegistryAndLegacyShareSnapshot(t *testing.T) {
	preserveGroupRatioSnapshot(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":                `{"paid":1.5,"free":0}`,
		"group_ratio_setting.group_group_ratio":          `{"tier":{"paid":0}}`,
		"group_ratio_setting.group_special_usable_group": `{"tier":{"+:paid":"visible"}}`,
	}))
	old := GetGroupRatioSetting()
	require.Equal(t, 1.5, GetGroupRatio("paid"))
	require.True(t, ContainsGroupRatio("free"))
	require.Zero(t, GetGroupRatio("free"))
	require.False(t, ContainsGroupRatio("unknown"))
	require.Equal(t, 1.0, GetGroupRatio("unknown"))
	value, found := GetGroupGroupRatio("tier", "paid")
	require.True(t, found)
	require.Zero(t, value)
	value, found = GetGroupGroupRatio("tier", "unknown")
	require.False(t, found)
	require.Equal(t, -1.0, value)

	copy := GetGroupRatioCopy()
	copy["free"] = 7
	require.Zero(t, GetGroupRatio("free"))
	require.NoError(t, UpdateGroupRatioByJSONString(`{"paid":2}`))
	current := GetGroupRatioSetting()
	require.JSONEq(t, `{"paid":2}`, current.GroupRatio.MarshalJSONString())
	require.JSONEq(t, `{"paid":1.5,"free":0}`, old.GroupRatio.MarshalJSONString())
	require.Same(t, old.GroupGroupRatio, current.GroupGroupRatio)
	require.Same(t, old.GroupSpecialUsableGroup, current.GroupSpecialUsableGroup)
	require.NoError(t, UpdateGroupGroupRatioByJSONString(`{}`))
	require.JSONEq(t, `{}`, GroupGroupRatio2JSONString())
	require.JSONEq(t, `{"paid":2}`, GroupRatio2JSONString())
	require.JSONEq(t, `{"tier":{"+:paid":"visible"}}`, GetGroupRatioSetting().GroupSpecialUsableGroup.MarshalJSONString())
}

func TestGroupRatioRejectedBatchKeepsEveryHandle(t *testing.T) {
	preserveGroupRatioSnapshot(t)
	require.NoError(t, UpdateGroupRatioSettings(map[string]string{
		"group_ratio":                `{"paid":1.25}`,
		"group_group_ratio":          `{"tier":{"paid":0.5}}`,
		"group_special_usable_group": `{"tier":{"-:hidden":"deny"}}`,
	}))
	original := GetGroupRatioSetting()
	for _, changes := range []map[string]string{
		{"group_ratio": `{"paid":2}`, "group_group_ratio": `{"tier":{"paid":"wrong"}}`},
		{"group_ratio": `{"paid":2}`, "group_special_usable_group": `{"tier":[]}`},
		{"group_ratio": `null`},
		{"group_ratio": `{"paid":null}`},
		{"group_ratio": `{"paid":-1}`},
		{"group_group_ratio": `null`},
		{"group_group_ratio": `{"tier":null}`},
		{"group_group_ratio": `{"tier":{"paid":null}}`},
		{"group_group_ratio": `{"tier":{"paid":-0.5}}`},
	} {
		require.Error(t, UpdateGroupRatioSettings(changes))
		current := GetGroupRatioSetting()
		require.Same(t, original.GroupRatio, current.GroupRatio)
		require.Same(t, original.GroupGroupRatio, current.GroupGroupRatio)
		require.Same(t, original.GroupSpecialUsableGroup, current.GroupSpecialUsableGroup)
	}
	require.Error(t, UpdateGroupRatioByJSONString(`{"paid":2,"bad":false}`))
	require.Error(t, UpdateGroupGroupRatioByJSONString(`{"tier":{"paid":[]}}`))
	require.Equal(t, 1.25, GetGroupRatio("paid"))
	require.JSONEq(t, `{"tier":{"paid":0.5}}`, GroupGroupRatio2JSONString())
}

func TestGroupRatioConcurrentRegistrySnapshots(t *testing.T) {
	preserveGroupRatioSnapshot(t)
	sets := []map[string]string{
		{"group_ratio": `{"g":1}`, "group_group_ratio": `{"t":{"g":1}}`, "group_special_usable_group": `{"t":{"g":"a"}}`},
		{"group_ratio": `{"g":2}`, "group_group_ratio": `{"t":{"g":2}}`, "group_special_usable_group": `{"t":{"g":"b"}}`},
	}
	require.NoError(t, UpdateGroupRatioSettings(sets[0]))
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		for i := range 200 {
			if ok, err := config.GlobalConfig.Update("group_ratio_setting", sets[i%2]); !ok || err != nil {
				t.Errorf("registry update: handled=%v err=%v", ok, err)
				return
			}
		}
	})
	for range 3 {
		wg.Go(func() {
			<-start
			for range 500 {
				s := GetGroupRatioSetting()
				base, _ := s.GroupRatio.Get("g")
				overrides, _ := s.GroupGroupRatio.Get("t")
				rules, _ := s.GroupSpecialUsableGroup.Get("t")
				if base != overrides["g"] || !(base == 1 && rules["g"] == "a" || base == 2 && rules["g"] == "b") {
					t.Errorf("mixed generation: %v %v %v", base, overrides, rules)
					return
				}
				_ = GetGroupRatioCopy()
				_, _ = GetGroupGroupRatio("t", "g")
			}
		})
	}
	close(start)
	wg.Wait()
}
