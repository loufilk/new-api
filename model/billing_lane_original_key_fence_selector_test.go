package model

import (
	"testing"

	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/stretchr/testify/require"
)

const (
	laneKeyFenceQAOptInEnvironment = "TEST_LANE_ORIGINAL_KEY_FENCE"
	laneKeyFenceQAOptInValue       = "fixed-disposable-original-writer-only"
)

// Only the dedicated lane build tag can install this slot. Unlike the shared
// opt-in, presence of the lane-specific environment variable is never a request
// to run ordinary model migrations, even when its value is empty or malformed.
var laneKeyFenceQATestMain func(*testing.M) int

func laneKeyFenceQASelection(tagged, laneOptInSet bool, laneOptIn, scopedOptIn string) scopedoriginalpgqa.Mode {
	if !tagged && !laneOptInSet {
		// Continue to the original scoped Chat selector; this is not yet
		// authority to enter an ordinary database bootstrap.
		return scopedoriginalpgqa.Ordinary
	}
	if !tagged || !laneOptInSet || laneOptIn != laneKeyFenceQAOptInValue || scopedOptIn != scopedoriginalpgqa.OptInValue {
		return scopedoriginalpgqa.Refuse
	}
	return scopedoriginalpgqa.Dedicated
}

func TestBillingLaneOriginalKeyFenceQASelection(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		tagged, laneOptInSet   bool
		laneOptIn, scopedOptIn string
		want                   scopedoriginalpgqa.Mode
	}{
		{name: "ordinary model bootstrap unchanged", want: scopedoriginalpgqa.Ordinary},
		{name: "leave valid scoped Chat to existing selector", scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Ordinary},
		{name: "leave malformed scoped Chat to existing selector", scopedOptIn: "malformed", want: scopedoriginalpgqa.Ordinary},
		{name: "bare lane opt-in without tag", laneOptInSet: true, laneOptIn: laneKeyFenceQAOptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "empty lane opt-in without tag", laneOptInSet: true, want: scopedoriginalpgqa.Refuse},
		{name: "malformed lane opt-in without tag", laneOptInSet: true, laneOptIn: "bad", want: scopedoriginalpgqa.Refuse},
		{name: "both exact opts without lane tag", laneOptInSet: true, laneOptIn: laneKeyFenceQAOptInValue, scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "tag without opt-ins", tagged: true, want: scopedoriginalpgqa.Refuse},
		{name: "tag with scoped opt-in only", tagged: true, scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "tag with lane opt-in only", tagged: true, laneOptInSet: true, laneOptIn: laneKeyFenceQAOptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "tag with empty lane opt-in", tagged: true, laneOptInSet: true, scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "tag with malformed lane opt-in", tagged: true, laneOptInSet: true, laneOptIn: "bad", scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Refuse},
		{name: "tag with malformed scoped opt-in", tagged: true, laneOptInSet: true, laneOptIn: laneKeyFenceQAOptInValue, scopedOptIn: "bad", want: scopedoriginalpgqa.Refuse},
		{name: "dedicated lane QA selector", tagged: true, laneOptInSet: true, laneOptIn: laneKeyFenceQAOptInValue, scopedOptIn: scopedoriginalpgqa.OptInValue, want: scopedoriginalpgqa.Dedicated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, laneKeyFenceQASelection(tc.tagged, tc.laneOptInSet, tc.laneOptIn, tc.scopedOptIn))
		})
	}
}
