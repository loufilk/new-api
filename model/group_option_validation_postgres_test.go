package model

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupGroupValidationPostgres(t *testing.T) {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL")
	}
	setupGroupRenameTest(t)
	catalog := groupCatalogRuntime.Load()
	t.Cleanup(func() { groupCatalogRuntime.Store(catalog) })
}

func TestGroupEditLegacyBlankAndGuardedClear(t *testing.T) {
	setupGroupValidationPostgres(t)
	seedGroupRenameOption(t, "GroupRatio", `{"paid":1}`)
	seedGroupRenameOption(t, "TopupGroupRatio", " ")
	require.NoError(t, InitOptionMapStrict())
	require.JSONEq(t, "{}", common.TopupGroupRatio2JSONString())
	check := func() {
		t.Helper()
		for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
			ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: mode})
			require.NoError(t, err)
			guard, err := BeginGroupConfigRead(ctx)
			require.NoError(t, err)
			require.NoError(t, guard.Finish())
		}
	}
	check()
	result, err := ApplyGroupRename(GroupRenameApplyRequest{
		Options:  map[string]string{"TopupGroupRatio": `{"paid":1.25}`},
		Expected: map[string]string{"TopupGroupRatio": " "},
	})
	require.NoError(t, err)
	require.False(t, result.RuntimeRefreshPending)
	require.Equal(t, 1.25, common.GetTopupGroupRatio("paid"))
	result, err = ApplyGroupRename(GroupRenameApplyRequest{
		Options:  map[string]string{"TopupGroupRatio": " \t "},
		Expected: map[string]string{"TopupGroupRatio": `{"paid":1.25}`},
	})
	require.NoError(t, err)
	require.False(t, result.RuntimeRefreshPending)
	require.Equal(t, "{}", result.AppliedOptions["TopupGroupRatio"])
	var stored Option
	require.NoError(t, DB.Where(&Option{Key: "TopupGroupRatio"}).First(&stored).Error)
	require.Equal(t, "{}", stored.Value)
	require.NoError(t, LoadOptionsFromDatabase())
	check()
	require.NoError(t, InitOptionMapStrict())
	check()
}

func TestGroupEditRejectsInvalidBatchBeforePublication(t *testing.T) {
	setupGroupValidationPostgres(t)
	seedGroupRenameOption(t, "GroupRatio", `{"paid":1}`)
	seedGroupRenameOption(t, "TopupGroupRatio", `{"paid":1.25}`)
	require.NoError(t, InitOptionMapStrict())
	for _, tc := range []struct{ key, value string }{
		{"TopupGroupRatio", "null"},
		{"TopupGroupRatio", `{"paid":null}`},
		{"TopupGroupRatio", `{"paid":-0.5}`},
		{"TopupGroupRatio", `{"paid":"bad"}`},
		{"UserUsableGroups", `{"paid":false}`},
		{"AutoGroups", `[null]`},
		{"ModelRequestRateLimitGroup", `{"paid":[1,2,3]}`},
		{"DefaultUseAutoGroup", "other"},
	} {
		err := UpdateOptionsBulk(map[string]string{"GroupRatio": `{"paid":2}`, tc.key: tc.value})
		require.ErrorIs(t, err, ErrGroupRenameInvalidOption)
		require.Zero(t, groupConfigAppliedVersion.Load())
		require.False(t, groupConfigRuntimeInvalid.Load())
		require.Equal(t, 1.0, ratio_setting.GetGroupRatio("paid"))
		require.Equal(t, 1.25, common.GetTopupGroupRatio("paid"))
	}
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	setGroupGuardOption(t, "GroupRatio", `{"paid":2}`)
	setGroupGuardOption(t, "TopupGroupRatio", `{"paid":"bad"}`)
	for _, reload := range []func() error{LoadOptionsFromDatabase, func() error { return applyGroupConfigInvalidation(1, nil, true) }} {
		require.Error(t, reload())
		require.True(t, groupConfigRuntimeInvalid.Load())
		require.Zero(t, groupConfigAppliedVersion.Load())
		require.Equal(t, 1.0, ratio_setting.GetGroupRatio("paid"))
		require.Equal(t, 1.25, common.GetTopupGroupRatio("paid"))
		common.OptionMapRWMutex.RLock()
		snapshot := common.OptionMap["TopupGroupRatio"]
		common.OptionMapRWMutex.RUnlock()
		require.Equal(t, `{"paid":1.25}`, snapshot)
	}
	require.NoError(t, UpdateOption("TopupGroupRatio", "{}"))
	require.False(t, groupConfigRuntimeInvalid.Load())
	require.Equal(t, 2.0, ratio_setting.GetGroupRatio("paid"))
}

func TestGroupEditSynchronizedAliasDeletionAndRealReferences(t *testing.T) {
	setupGroupValidationPostgres(t)
	const alias = "group_ratio_setting.group_ratio"
	for _, key := range []string{"GroupRatio", alias} {
		seedGroupRenameOption(t, key, `{"retain":1,"retired":2}`)
	}
	seedGroupRenameOption(t, "TopupGroupRatio", `{"retired":1}`)
	require.ErrorIs(t, UpdateOption("GroupRatio", `{"retain":1}`), ErrGroupRenameReferencedGroup)
	require.NoError(t, UpdateOptionsBulk(map[string]string{"GroupRatio": `{"retain":1}`, "TopupGroupRatio": "{}"}))
	for _, key := range []string{"GroupRatio", alias} {
		var value map[string]float64
		loadGroupRenameOptionJSON(t, key, &value)
		require.Equal(t, map[string]float64{"retain": 1}, value)
	}
}

func TestGroupEditDoesNotEnumerateIdentitiesForAdjustment(t *testing.T) {
	setupGroupValidationPostgres(t)
	seedGroupRenameOption(t, "GroupRatio", `{"paid":1}`)
	setGroupConfigAppliedVersion(0)
	const hook = "group_adjustment_no_enumeration"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" || tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("unexpected identity query"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, DB.Callback().Query().Remove(hook)) })
	result, err := ApplyGroupRename(GroupRenameApplyRequest{Options: map[string]string{"GroupRatio": `{"paid":2}`}})
	require.NoError(t, err)
	require.False(t, result.RuntimeRefreshPending)
	require.Equal(t, 2.0, ratio_setting.GetGroupRatio("paid"))
}

func TestGroupPublicLineStorageBounds(t *testing.T) {
	setupGroupValidationPostgres(t)
	records := map[string]PublicModelLineRecord{"paid": {
		ID: "line-" + strings.Repeat("0", 32), PublishedAt: 1,
		PublicModelLineSettings: PublicModelLineSettings{Label: "Standard"},
	}}
	require.NoError(t, writeGroupCatalogSidecarTx(DB, publicModelLinesOptionKey, records))
	oversize := map[string]string{"ignored": strings.Repeat("x", maxPublicLineBytes)}
	require.ErrorIs(t, writeGroupCatalogSidecarTx(DB, publicModelLinesOptionKey, oversize), ErrInvalidPublicModelLines)
	after, err := readPublicModelLineRecords(DB)
	require.NoError(t, err)
	require.Equal(t, records, after)
}

func TestGroupEditCommittedRefreshFailureIsSeparate(t *testing.T) {
	setupGroupValidationPostgres(t)
	seedGroupRenameOption(t, "GroupRatio", `{"paid":1}`)
	const hook = "group_edit_committed_reload_failure"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "subscription_plans" {
			tx.AddError(errors.New("deferred plan refresh"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
	result, err := ApplyGroupRename(GroupRenameApplyRequest{Options: map[string]string{"TopupGroupRatio": `{"paid":1.25}`}})
	require.NoError(t, err)
	require.True(t, result.RuntimeRefreshPending)
	require.True(t, groupConfigRuntimeInvalid.Load())
	require.Zero(t, groupConfigAppliedVersion.Load())
	var after map[string]float64
	loadGroupRenameOptionJSON(t, "TopupGroupRatio", &after)
	require.Equal(t, 1.25, after["paid"])
	require.NoError(t, DB.Callback().Query().Remove(hook))
	require.NoError(t, LoadOptionsFromDatabase())
	require.False(t, groupConfigRuntimeInvalid.Load())
	require.EqualValues(t, 1, groupConfigAppliedVersion.Load())
}
