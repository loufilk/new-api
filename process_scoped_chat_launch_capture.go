package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	"github.com/QuantumNous/new-api/model"
)

// scopedChatLaunchCapture retains values from the ORIGINAL process environment.
// The closure owns copies, not the supplied lookup or its backing map. This is
// input provenance, NOT proof that a process or network is isolated. No caller
// exists in main.go; no environment flag can supply that missing proof.
//
// Raw scope and misconfigured launch values are deliberately kept out of struct
// fields, descriptions and returned plans. They may contain account IDs or a
// secret mistakenly pasted into a setting.
type scopedChatLaunchCapture struct {
	evaluate func(string) (scopedChatLaunchPlan, error)
}

func (scopedChatLaunchCapture) String() string {
	return "scoped Chat launch environment snapshot; no activation authority"
}

func (c scopedChatLaunchCapture) GoString() string { return c.String() }

// captureScopedChatLaunchBeforeDotenv must eventually be called before
// loadStartupDotenv, with the real os.LookupEnv, exactly once by the startup
// coordinator. It does not call os.LookupEnv itself, load .env, interpret CLI
// arguments, change the global scope, open resources, or invoke configuration
// or runtime callbacks.
// Evaluation belongs AFTER the existing CLI/migration/help/version exits.
//
// Both reservation variables are read once even when absent or off. A later
// .env load or environment mutation cannot complete a partly explicit pair.
// The remaining reads freeze literal launch predicates, not derived defaults
// such as common.IsMasterNode, which treats some missing values as master.
func captureScopedChatLaunchBeforeDotenv(lookup func(string) (string, bool)) scopedChatLaunchCapture {
	if lookup == nil {
		return scopedChatLaunchCapture{}
	}
	arm, armSet := lookup(scopedTextReservationLaunchEnv)
	targets, targetsSet := lookup(outputreservationscope.EnvKey)
	role, roleSet := lookup(processRoleEnv)
	node, nodeSet := lookup("NODE_TYPE")
	mode, modeSet := lookup("CORE_IM21_MIGRATION_MODE")
	bind, bindSet := lookup("HTTP_BIND_ADDRESS")
	host, _ := lookup("HOST")
	adminRead, _ := lookup(adminReadIngressEnv)
	desktopProof, _ := lookup("NEW_API_ELECTRON_STARTUP_PROOF")

	return scopedChatLaunchCapture{evaluate: func(actualMode string) (scopedChatLaunchPlan, error) {
		if !armSet || arm == "" || arm == "off" {
			// Preserve legacy off behaviour, including stale malformed TARGETS
			// and unrelated launch settings. No parsing or clearing takes place.
			return scopedChatLaunchPlan{}, nil
		}
		if arm != scopedTextReservationLaunchV1 {
			return scopedChatLaunchPlan{}, errors.New(scopedTextReservationLaunchEnv + ": expected off or scoped-text-v1")
		}
		if !targetsSet || targets == "" {
			return scopedChatLaunchPlan{}, errors.New(outputreservationscope.EnvKey + ": requires an explicit non-empty original launch value")
		}
		if _, err := outputreservationscope.Parse(targets); err != nil {
			return scopedChatLaunchPlan{}, outputreservationscope.ErrInvalidTargets
		}
		entries := strings.Split(targets, ",")
		for _, entry := range entries {
			// The shared parser has already proved the exact account:protocol
			// grammar. This FIRST ingress composition is Chat-only; do not arm
			// Responses/Claude through a partially implemented startup path.
			_, endpoint, _ := strings.Cut(entry, ":")
			if endpoint != string(outputreservationscope.Chat) {
				return scopedChatLaunchPlan{}, errors.New("scoped Chat startup requires only explicitly selected chat targets")
			}
		}
		if !modeSet || mode != model.IM21Serve || actualMode != model.IM21Serve {
			return scopedChatLaunchPlan{}, errors.New("scoped Chat startup requires original explicit managed serve mode")
		}
		if !roleSet || role != "combined" || !nodeSet || node != "master" {
			return scopedChatLaunchPlan{}, errors.New("scoped Chat startup requires original explicit combined master")
		}
		if !bindSet || bind != "127.0.0.1" || (host != "" && host != bind) {
			return scopedChatLaunchPlan{}, errors.New("scoped Chat startup requires original literal 127.0.0.1 bind and no conflicting HOST")
		}
		if (adminRead != "" && adminRead != "off") || desktopProof != "" {
			return scopedChatLaunchPlan{}, errors.New("scoped Chat startup is incompatible with admin-read or desktop launch")
		}
		policy, err := parseServingProcessPolicy(role, true)
		if err != nil {
			// The exact role was checked above. Never expose raw launch values
			// even if a later change makes the descriptive policy incompatible.
			return scopedChatLaunchPlan{}, errors.New("scoped Chat combined master policy is unavailable")
		}
		return scopedChatLaunchPlan{held: true, pairs: len(entries), process: policy}, nil
	}}
}

// planFor must receive the existing startup coordinator's already classified
// invocation. It neither replaces IM21MigrationMode/validateIM21MigratorArgs nor
// decides whether help/version/plugin CLI is a serving process. Non-serving and
// migration paths remain exempt, including with a missing capture or bad values.
func (c scopedChatLaunchCapture) planFor(serving bool, actualMode string) (scopedChatLaunchPlan, error) {
	if !serving || actualMode == model.IM21Migrate {
		return scopedChatLaunchPlan{}, nil
	}
	if c.evaluate == nil {
		return scopedChatLaunchPlan{}, errors.New("scoped Chat original launch capture is unavailable")
	}
	return c.evaluate(actualMode)
}

// A valid explicit request is a HOLD, never permission to configure or serve.
// There is intentionally no enable/bind callback, capsule bool, env attestation,
// exported ready bit or proof constructor. Independent capsule enforcement and
// runtime evidence do not exist here, and cannot be replaced by literal loopback.
// The descriptive master capabilities do not start or own any worker.
type scopedChatLaunchPlan struct {
	held    bool
	pairs   int
	process servingProcessPolicy
}

func (p scopedChatLaunchPlan) String() string {
	if !p.held {
		return "scoped Chat launch=off; existing startup unchanged"
	}
	return fmt.Sprintf("scoped Chat launch=HOLD validated_pairs=%d; independent capsule and runtime qualification pending", p.pairs)
}

func (p scopedChatLaunchPlan) GoString() string { return p.String() }

// requirements returns a fresh copy so a caller cannot mutate another plan.
// These are obligations for a separately reviewed future integration, NOT
// claims that a flag, parser success, test stub or resource check satisfied them.
func (p scopedChatLaunchPlan) requirements() []string {
	if !p.held {
		return nil
	}
	return []string{
		"independently-enforced-no-egress-capsule-with-isolated-loopback-dependencies",
		"actual-launch-matches-original-snapshot-and-pinned-executable-release-schema-receipts",
		"one-strict-persisted-option-load-with-global-reservation-mode-off-or-empty",
		"same-application-plugin-refresh-and-original-owner-refund-drain-custody",
		"authenticated-chat-request-shape-plugin-tariff-wire-and-settlement-qualification",
	}
}
