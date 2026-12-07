package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	"github.com/QuantumNous/new-api/service"
)

const scopedTextReservationLaunchEnv = "BILLING_TEXT_OUTPUT_RESERVATION_LAUNCH"
const scopedTextReservationLaunchV1 = "scoped-text-v1"

// This source-only startup unit has NO main.go caller. The separate versioned
// arm prevents an old, previously inert TARGETS value from enabling the pilot
// merely because an operator upgrades the binary. Neither parsing nor describing
// this unit changes a request, opens resources, or grants rollout approval.
type scopedTextReservationStartup struct {
	pairs     int
	configure func() error
	loaded    func()
}

// String intentionally describes only aggregate, non-identifying policy. The
// original target text is kept inside the configuration closure, not a struct
// string field that could accidentally be printed with %+v.
func (p scopedTextReservationStartup) String() string {
	if p.configure == nil {
		return "scoped text output reservation launch=off"
	}
	return fmt.Sprintf("scoped text output reservation launch=%s validated_pairs=%d; runtime qualification pending", scopedTextReservationLaunchV1, p.pairs)
}

// serving must describe an actual serving job. Migration and CLI paths remain
// exempt, including from validation of otherwise irrelevant environment values.
// A future caller must parse once before resources or producers are started.
func prepareScopedTextReservationStartup(serving bool, arm, targets string) (scopedTextReservationStartup, error) {
	return prepareScopedTextReservationStartupWith(serving, arm, targets,
		service.ConfigureTextOutputReservationTargets,
		service.LogTextOutputReservationTargetConflict)
}

func prepareScopedTextReservationStartupWith(serving bool, arm, targets string, configure func(string) error, loaded func()) (scopedTextReservationStartup, error) {
	if !serving || arm == "" || arm == "off" {
		// Do not parse, clear, log or activate a stale TARGETS value. This is the
		// exact compatibility path; the existing global mode is untouched.
		return scopedTextReservationStartup{}, nil
	}
	if arm != scopedTextReservationLaunchV1 {
		return scopedTextReservationStartup{}, errors.New(scopedTextReservationLaunchEnv + ": expected off or scoped-text-v1")
	}
	if targets == "" {
		return scopedTextReservationStartup{}, errors.New(outputreservationscope.EnvKey + ": explicit non-empty scope is required for scoped-text-v1")
	}
	if _, err := outputreservationscope.Parse(targets); err != nil {
		return scopedTextReservationStartup{}, outputreservationscope.ErrInvalidTargets
	}
	if configure == nil || loaded == nil {
		return scopedTextReservationStartup{}, errors.New("scoped text output reservation startup dependencies are unavailable")
	}
	return scopedTextReservationStartup{
		pairs: strings.Count(targets, ",") + 1,
		configure: func() error {
			if err := configure(targets); err != nil {
				// Never forward dependency errors that might include raw scope.
				return errors.New("scoped text output reservation configuration failed")
			}
			return nil
		},
		loaded: loaded,
	}, nil
}

// bindBeforeResources is a startup-only operation, not a runtime switch. The
// returned callback belongs immediately after option loading, before workers or
// HTTP admission. A failed bind must terminate startup before opening resources.
// No callback is returned on failure, and the off path never touches service
// state. A future integrator must invoke this once on the startup goroutine.
func (p scopedTextReservationStartup) bindBeforeResources() (optionsLoaded func(), err error) {
	if p.configure == nil {
		return nil, nil
	}
	if err := p.configure(); err != nil {
		return nil, err
	}
	return p.loaded, nil
}
