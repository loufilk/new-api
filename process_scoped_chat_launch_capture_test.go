package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	"github.com/QuantumNous/new-api/model"
)

// These are pure source regressions, not a real launch/capsule or qualification
// fixture. They never read the process environment, call the service configurator,
// load options, open DB/Redis, register producers, or exercise an HTTP endpoint.
func scopedChatCaptureFixture() map[string]string {
	return map[string]string{
		scopedTextReservationLaunchEnv: scopedTextReservationLaunchV1,
		outputreservationscope.EnvKey:  "901:chat,902:chat",
		processRoleEnv:                 "combined",
		"NODE_TYPE":                    "master",
		"CORE_IM21_MIGRATION_MODE":     model.IM21Serve,
		"HTTP_BIND_ADDRESS":            "127.0.0.1",
	}
}

func scopedChatMapLookup(env map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, present := env[key]
		return value, present
	}
}

func TestScopedChatCaptureReadsOriginalPairOnce(t *testing.T) {
	env := scopedChatCaptureFixture()
	counts := make(map[string]int)
	var order []string
	captured := captureScopedChatLaunchBeforeDotenv(func(key string) (string, bool) {
		counts[key]++
		order = append(order, key)
		return scopedChatMapLookup(env)(key)
	})
	if len(order) != 9 || order[0] != scopedTextReservationLaunchEnv || order[1] != outputreservationscope.EnvKey {
		t.Fatal("original explicit pair must be read once before all launch predicates")
	}
	for _, key := range []string{
		scopedTextReservationLaunchEnv, outputreservationscope.EnvKey, processRoleEnv,
		"NODE_TYPE", "CORE_IM21_MIGRATION_MODE", "HTTP_BIND_ADDRESS", "HOST",
		adminReadIngressEnv, "NEW_API_ELECTRON_STARTUP_PROOF",
	} {
		if counts[key] != 1 {
			t.Fatalf("lookup count for %s = %d; want one", key, counts[key])
		}
	}
	// Simulate dotenv or later mutation without actually reading/writing any
	// environment. The snapshot must not retain this map or lookup callback.
	for key := range env {
		env[key] = "private-late-mutated-value"
	}
	for range 2 {
		plan, err := captured.planFor(true, model.IM21Serve)
		if err != nil || !plan.held || plan.pairs != 2 || len(plan.requirements()) != 5 {
			t.Fatalf("frozen literal intent must remain a two-pair HOLD: %v", err)
		}
	}
	if len(order) != 9 {
		t.Fatal("evaluation reread environment")
	}
}

func TestScopedChatDotenvCannotArmOrCompleteOriginalPair(t *testing.T) {
	for _, tc := range []struct {
		name         string
		arm, targets bool
		wantError    bool
	}{
		{"neither was explicit", false, false, false},
		{"only targets were explicit", false, true, false},
		{"only arm was explicit", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := scopedChatCaptureFixture()
			if !tc.arm {
				delete(env, scopedTextReservationLaunchEnv)
			}
			if !tc.targets {
				delete(env, outputreservationscope.EnvKey)
			}
			capture := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(env))
			// A later valid value must never supply an originally absent arm
			// or scope. No actual dotenv loader is called by this test.
			env[scopedTextReservationLaunchEnv] = scopedTextReservationLaunchV1
			env[outputreservationscope.EnvKey] = "901:chat"
			plan, err := capture.planFor(true, model.IM21Serve)
			if (err != nil) != tc.wantError || plan.held || len(plan.requirements()) != 0 {
				t.Fatal("dotenv-like values changed original launch authority")
			}
		})
	}
}

func TestScopedChatAbsentOffAndNonServingPreserveCompatibility(t *testing.T) {
	for _, arm := range []string{"", "off"} {
		env := map[string]string{
			scopedTextReservationLaunchEnv: arm,
			outputreservationscope.EnvKey:  "private-invalid-targets",
			processRoleEnv:                 "private-invalid-role",
			"HTTP_BIND_ADDRESS":            "0.0.0.0",
		}
		plan, err := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(env)).planFor(true, "")
		if err != nil || plan.held || plan.pairs != 0 || plan.requirements() != nil {
			t.Fatal("disabled launch validated unrelated settings or changed state")
		}
	}
	invalid := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(map[string]string{
		scopedTextReservationLaunchEnv: "private-invalid-arm",
		outputreservationscope.EnvKey:  "private-invalid-targets",
	}))
	for _, capture := range []scopedChatLaunchCapture{invalid, {}} {
		for _, mode := range []string{"", model.IM21Serve, model.IM21Migrate} {
			plan, err := capture.planFor(false, mode)
			if err != nil || plan.held {
				t.Fatal("CLI/help/version job was not exempt")
			}
		}
		plan, err := capture.planFor(true, model.IM21Migrate)
		if err != nil || plan.held {
			t.Fatal("migration job was not exempt")
		}
	}
}

func TestScopedChatCaptureRejectsUnprovenLiteralLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, key, value string
		unset            bool
	}{
		{"unknown arm", scopedTextReservationLaunchEnv, "private-secret-arm", false},
		{"arm whitespace", scopedTextReservationLaunchEnv, "scoped-text-v1 ", false},
		{"missing targets", outputreservationscope.EnvKey, "", true},
		{"empty targets", outputreservationscope.EnvKey, "", false},
		{"duplicate targets", outputreservationscope.EnvKey, "901:chat,901:chat", false},
		{"mixed targets", outputreservationscope.EnvKey, "901:chat,902:responses", false},
		{"claude target", outputreservationscope.EnvKey, "901:claude", false},
		{"implicit role", processRoleEnv, "", true},
		{"empty role", processRoleEnv, "", false},
		{"role whitespace", processRoleEnv, "combined ", false},
		{"gateway role", processRoleEnv, "gateway", false},
		{"implicit master", "NODE_TYPE", "", true},
		{"empty node", "NODE_TYPE", "", false},
		{"node typo", "NODE_TYPE", "mastre", false},
		{"slave", "NODE_TYPE", "slave", false},
		{"implicit mode", "CORE_IM21_MIGRATION_MODE", "", true},
		{"wrong launch mode", "CORE_IM21_MIGRATION_MODE", "migrate", false},
		{"missing bind", "HTTP_BIND_ADDRESS", "", true},
		{"wildcard bind", "HTTP_BIND_ADDRESS", "0.0.0.0", false},
		{"hostname not literal", "HTTP_BIND_ADDRESS", "localhost", false},
		{"port in bind", "HTTP_BIND_ADDRESS", "127.0.0.1:3000", false},
		{"unqualified v6", "HTTP_BIND_ADDRESS", "::1", false},
		{"conflicting fallback", "HOST", "0.0.0.0", false},
		{"other ingress", adminReadIngressEnv, "isolated-aggregate", false},
		{"unknown ingress", adminReadIngressEnv, "private-secret-ingress", false},
		{"desktop launch", "NEW_API_ELECTRON_STARTUP_PROOF", "private-secret-proof", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := scopedChatCaptureFixture()
			if tc.unset {
				delete(env, tc.key)
			} else {
				env[tc.key] = tc.value
			}
			plan, err := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(env)).planFor(true, model.IM21Serve)
			if err == nil || plan.held || plan.pairs != 0 {
				t.Fatal("invalid explicit launch must fail before making a plan")
			}
			if strings.Contains(err.Error(), "private-secret") || strings.Contains(err.Error(), "901") {
				t.Fatal("error leaked a raw launch value")
			}
		})
	}
	capture := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(scopedChatCaptureFixture()))
	for _, mode := range []string{"", "private-wrong-mode"} {
		if _, err := capture.planFor(true, mode); err == nil {
			t.Fatal("non-managed actual serving path accepted")
		}
	}
	if _, err := (scopedChatLaunchCapture{}).planFor(true, model.IM21Serve); err == nil {
		t.Fatal("missing capture accepted for a serving invocation")
	}
}

func TestScopedChatValidLiteralLaunchIsAlwaysHold(t *testing.T) {
	for _, host := range []string{"", "127.0.0.1"} {
		env := scopedChatCaptureFixture()
		env["HOST"] = host
		env[adminReadIngressEnv] = "off"
		capture := captureScopedChatLaunchBeforeDotenv(scopedChatMapLookup(env))
		plan, err := capture.planFor(true, model.IM21Serve)
		if err != nil || !plan.held || plan.pairs != 2 || plan.process.role != "combined" ||
			plan.process.capabilities&capabilityLegacyMasterDuties == 0 {
			t.Fatal("literal combined master intent not described correctly")
		}
		// A listener address, env value and descriptive worker bits provide no
		// namespace/network/credential or runtime receipt proof. HOLD remains.
		if !strings.Contains(plan.String(), "HOLD") || len(plan.requirements()) != 5 {
			t.Fatal("valid literal settings were mistaken for runtime qualification")
		}
		requirements := plan.requirements()
		requirements[0] = "synthetic caller mutation"
		if plan.requirements()[0] == requirements[0] {
			t.Fatal("caller can mutate another plan's independent obligations")
		}
		for _, format := range []string{"%v", "%+v", "%#v"} {
			for _, value := range []any{capture, plan} {
				got := fmt.Sprintf(format, value)
				if strings.Contains(got, "901") || strings.Contains(got, "902") || strings.Contains(got, "127.0.0.1") {
					t.Fatal("description exposed private frozen configuration")
				}
			}
		}
	}
}
