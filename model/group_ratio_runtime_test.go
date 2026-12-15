package model

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

// Like the group-rename fixtures, this requires an exclusive disposable DB.
func TestGroupRatioPostgresStartupAndReload(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL")
	}
	const (
		dotted    = "group_ratio_setting.group_ratio"
		nested    = "group_ratio_setting.group_group_ratio"
		special   = "group_ratio_setting.group_special_usable_group"
		base      = `{"paid":1.5,"free":0,"precise":0.12500000000000001}`
		overrides = `{"tier":{"paid":0}}`
		rules     = `{"tier":{"+:paid":"visible"}}`
	)
	for _, tc := range []struct{ name, key, groupKey, absent, absentGroup string }{
		{"canonical only", "GroupRatio", "GroupGroupRatio", dotted, nested},
		{"dotted only", dotted, nested, "GroupRatio", "GroupGroupRatio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupGroupRenameTest(t)
			catalog := groupCatalogRuntime.Load()
			t.Cleanup(func() { groupCatalogRuntime.Store(catalog) })
			t.Setenv(UserGroupPricingEnabledEnv, "false")
			// Seed the DB directly: the write API would already synchronize aliases.
			setGroupGuardOption(t, tc.key, base)
			setGroupGuardOption(t, tc.groupKey, overrides)
			setGroupGuardOption(t, special, rules)
			require.NoError(t, InitOptionMapStrict())
			checkMirrors := func(wantBase, wantOverrides, wantRules string) {
				t.Helper()
				common.OptionMapRWMutex.RLock()
				defer common.OptionMapRWMutex.RUnlock()
				require.Equal(t, wantBase, common.OptionMap["GroupRatio"])
				require.Equal(t, wantBase, common.OptionMap[dotted])
				require.Equal(t, wantOverrides, common.OptionMap["GroupGroupRatio"])
				require.Equal(t, wantOverrides, common.OptionMap[nested])
				require.Equal(t, wantRules, common.OptionMap[special])
			}
			checkMirrors(base, overrides, rules)
			configured, err := loadConfiguredGroupNamesTx(DB)
			require.NoError(t, err)
			require.Contains(t, configured, "precise")
			require.Equal(t, 1.5, ratio_setting.GetGroupRatio("paid"))
			require.True(t, ratio_setting.ContainsGroupRatio("free"))
			require.Zero(t, ratio_setting.GetGroupRatio("free"))
			before, err := GetRequestUserGroupPricing(nil, 1, "tier")
			require.NoError(t, err)
			quote := before.ResolveGroupRatio("tier", "paid")
			require.Zero(t, quote.GroupRatio)
			require.True(t, quote.HasSpecialRatio)
			require.Equal(t, "group_override", quote.RateSource)
			require.Zero(t, before.ResolveGroupRatio("tier", "free").GroupRatio)

			const next = `{"paid":2,"free":3,"precise":0.12500000000000001}`
			const nextOverrides = `{"tier":{"paid":0.5}}`
			const nextRules = `{"tier":{"-:paid":"hidden"}}`
			setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
			setGroupGuardOption(t, tc.key, next)
			setGroupGuardOption(t, tc.groupKey, `{"tier":{"paid":"bad"}}`)
			setGroupGuardOption(t, special, nextRules)
			prior := ratio_setting.GetGroupRatioSetting()
			for _, reload := range []func() error{LoadOptionsFromDatabase, func() error { return applyGroupConfigInvalidation(1, nil, true) }} {
				require.Error(t, reload())
				require.True(t, groupConfigRuntimeInvalid.Load())
				require.Zero(t, groupConfigAppliedVersion.Load())
				current := ratio_setting.GetGroupRatioSetting()
				require.Same(t, prior.GroupRatio, current.GroupRatio)
				require.Same(t, prior.GroupGroupRatio, current.GroupGroupRatio)
				require.Same(t, prior.GroupSpecialUsableGroup, current.GroupSpecialUsableGroup)
				checkMirrors(base, overrides, rules)
			}

			setGroupGuardOption(t, tc.groupKey, nextOverrides)
			require.NoError(t, applyGroupConfigInvalidation(1, nil, true))
			require.False(t, groupConfigRuntimeInvalid.Load())
			checkMirrors(next, nextOverrides, nextRules)
			var count int64
			require.NoError(t, DB.Model(&Option{}).Where("key IN ?", []string{tc.absent, tc.absentGroup}).Count(&count).Error)
			require.Zero(t, count, "runtime synchronization must not backfill stored options")
			after, err := GetRequestUserGroupPricing(nil, 1, "tier")
			require.NoError(t, err)
			require.Equal(t, 0.5, after.ResolveGroupRatio("tier", "paid").GroupRatio)
			require.Equal(t, 3.0, after.ResolveGroupRatio("tier", "free").GroupRatio)
			require.Zero(t, before.ResolveGroupRatio("tier", "paid").GroupRatio)
			require.Zero(t, before.ResolveGroupRatio("tier", "free").GroupRatio)
			require.JSONEq(t, nextRules, ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.MarshalJSONString())

			// Float64 would incorrectly equate these persisted literals.
			setGroupGuardOption(t, tc.absent, `{"paid":2,"free":3,"precise":0.125}`)
			setGroupGuardOption(t, tc.groupKey, `{}`)
			setGroupGuardOption(t, groupConfigVersionOptionKey, "2")
			require.ErrorIs(t, applyGroupConfigInvalidation(2, nil, true), ErrGroupRenameInvalidOption)
			require.Equal(t, int64(1), groupConfigAppliedVersion.Load())
			checkMirrors(next, nextOverrides, nextRules)
			require.JSONEq(t, nextOverrides, ratio_setting.GroupGroupRatio2JSONString())
		})
	}
}
