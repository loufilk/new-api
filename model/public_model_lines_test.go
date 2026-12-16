package model

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupRenameSavesSelectableGroupsWithoutRatioEdit(t *testing.T) {
	setupGroupRenameTest(t)
	const before = `{"default":"Standard"}`
	const after = `{"default":"Standard","<Claude>one":"","<Claude>two":""}`
	seedGroupRenameOption(t, "GroupRatio", `{"default":1,"<Claude>one":1.5,"<Claude>two":1.8}`)
	seedGroupRenameOption(t, "UserUsableGroups", before)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(before))

	request := GroupRenameApplyRequest{
		Options:  map[string]string{"UserUsableGroups": after},
		Expected: map[string]string{"UserUsableGroups": before},
	}
	result, err := ApplyGroupRename(request)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Options)
	assert.Equal(t, request.Options, result.AppliedOptions)

	var usable map[string]string
	loadGroupRenameOptionJSON(t, "UserUsableGroups", &usable)
	assert.Equal(t, map[string]string{"default": "Standard", "<Claude>one": "", "<Claude>two": ""}, usable)
	assert.Equal(t, usable, setting.GetUserUsableGroupsCopy())
	var ratios map[string]float64
	loadGroupRenameOptionJSON(t, "GroupRatio", &ratios)
	assert.Equal(t, map[string]float64{"default": 1, "<Claude>one": 1.5, "<Claude>two": 1.8}, ratios)

	_, err = ApplyGroupRename(request)
	require.ErrorIs(t, err, ErrGroupRenameStale)
}

func TestGroupRenameRetiresPublicLinesUsingEffectiveVisibility(t *testing.T) {
	const special = "group_ratio_setting.group_special_usable_group"
	const both = `{"standard":"","premium":""}`
	const restricted = `{"default":{"-:premium":""}}`
	for _, tc := range []struct {
		name          string
		runtimeUsable string
		storedRules   string
		options       map[string]string
		keepPremium   bool
	}{
		{
			name:          "deselection replaces the previous list even alongside a price edit",
			runtimeUsable: both,
			storedRules:   `{}`,
			options:       map[string]string{"GroupRatio": `{"standard":1,"premium":2}`, "UserUsableGroups": `{"standard":""}`},
		},
		{
			name:          "special rule alone withdraws a restricted line",
			runtimeUsable: both,
			storedRules:   `{}`,
			options:       map[string]string{special: restricted},
		},
		{
			name:          "ratio edit respects an unchanged restriction",
			runtimeUsable: both,
			storedRules:   restricted,
			options:       map[string]string{"GroupRatio": `{"standard":1,"premium":2}`},
		},
		{
			name:          "stale runtime cannot withdraw an eligible line",
			runtimeUsable: `{"standard":""}`,
			storedRules:   `{}`,
			options:       map[string]string{"GroupRatio": `{"standard":1,"premium":2}`},
			keepPremium:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupGroupRenameTest(t)
			seedGroupRenameOption(t, "GroupRatio", `{"standard":1,"premium":1.5}`)
			seedGroupRenameOption(t, "UserUsableGroups", both)
			seedGroupRenameOption(t, special, tc.storedRules)
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(tc.runtimeUsable))
			seedGroupRenameOption(t, publicModelLinesOptionKey, `{
				"standard":{"id":"line-00000000000000000000000000000001","label":"Basic","published_at":1},
				"premium":{"id":"line-00000000000000000000000000000002","label":"Plus","published_at":2}
			}`)

			_, err := ApplyGroupRename(GroupRenameApplyRequest{Options: tc.options})
			require.NoError(t, err)
			lines, err := readPublicModelLineRecords(DB)
			require.NoError(t, err)
			assert.Equal(t, "line-00000000000000000000000000000001", lines["standard"].ID)
			if tc.keepPremium {
				assert.Equal(t, "line-00000000000000000000000000000002", lines["premium"].ID)
			} else {
				assert.NotContains(t, lines, "premium")
			}
		})
	}
}
