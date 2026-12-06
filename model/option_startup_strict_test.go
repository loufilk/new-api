package model

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func TestStrictOptionStartupLoadsOnceAndRedactsFailure(t *testing.T) {
	var steps []string
	underlying := errors.New("synthetic-private-option-value")
	err := initOptionMapStrictWith(
		func() { steps = append(steps, "seed") },
		func() error { steps = append(steps, "load"); return underlying },
		func() startupOptionState {
			t.Fatal("must not consider state after failed load")
			return startupOptionState{}
		},
	)
	if err != errStrictStartupOptionLoad || errors.Is(err, underlying) || strings.Contains(err.Error(), "synthetic-private-option-value") {
		t.Fatalf("unsafe startup error: %v", err)
	}
	if !reflect.DeepEqual(steps, []string{"seed", "load"}) {
		t.Fatalf("startup must seed then load once: %v", steps)
	}
}

func TestStrictOptionStartupRequiresValidLoadedState(t *testing.T) {
	valid := startupOptionState{
		groupInitialized: true,
		quota:            operation_setting.QuotaSetting{PreConsumeMultiplier: 1, TrustQuotaUSD: 0},
	}
	for _, tc := range []struct {
		name   string
		change func(*startupOptionState)
		want   error
	}{
		{"absent row uses valid fresh-process default", func(*startupOptionState) {}, nil},
		{"explicit off", func(s *startupOptionState) { s.quota.OutputReserveMode = "off" }, nil},
		{"explicit observe", func(s *startupOptionState) { s.quota.OutputReserveMode = "observe" }, nil},
		{"explicit enforce", func(s *startupOptionState) { s.quota.OutputReserveMode = "enforce" }, nil},
		{"uninitialized group", func(s *startupOptionState) { s.groupInitialized = false }, errStrictStartupGroupState},
		{"invalid group despite successful loader", func(s *startupOptionState) { s.groupInvalid = true }, errStrictStartupGroupState},
		{"unknown quota mode", func(s *startupOptionState) { s.quota.OutputReserveMode = "private-value" }, errStrictStartupQuotaOption},
		{"malformed quota mode", func(s *startupOptionState) { s.quota.OutputReserveMode = " off" }, errStrictStartupQuotaOption},
		{"nonpositive multiplier", func(s *startupOptionState) { s.quota.PreConsumeMultiplier = 0 }, errStrictStartupQuotaOption},
		{"nonfinite trust", func(s *startupOptionState) { s.quota.TrustQuotaUSD = math.NaN() }, errStrictStartupQuotaOption},
		{"negative trust", func(s *startupOptionState) { s.quota.TrustQuotaUSD = -1 }, errStrictStartupQuotaOption},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			tc.change(&s)
			var steps []string
			err := initOptionMapStrictWith(
				func() { steps = append(steps, "seed") },
				func() error { steps = append(steps, "load"); return nil },
				func() startupOptionState { steps = append(steps, "state"); return s },
			)
			if err != tc.want {
				t.Fatalf("unexpected startup result: got %v want %v", err, tc.want)
			}
			if !reflect.DeepEqual(steps, []string{"seed", "load", "state"}) {
				t.Fatalf("startup must inspect once after load: %v", steps)
			}
		})
	}
}
