package main

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// Source-wiring regression only: no Compose invocation, listener, database or
// worker is started. Existing role-policy cases exercise the application guard.
func TestServingComposePassesRoleToFailFastGuard(t *testing.T) {
	data, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	type roleService struct {
		Environment []string `yaml:"environment"`
	}
	// Decode only the two NewAPI services; the Redis and PostgreSQL services
	// use mapping-style environment entries, not a string sequence.
	var compose struct {
		Services struct {
			Serving   *roleService `yaml:"new-api"`
			Migration *roleService `yaml:"new-api-migrate"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal(err)
	}
	serving := compose.Services.Serving
	if serving == nil {
		t.Fatal("serving service missing")
	}
	const expected = "NEWAPI_PROCESS_ROLE=${NEWAPI_PROCESS_ROLE:-combined}"
	count := 0
	for _, entry := range serving.Environment {
		name, _, _ := strings.Cut(entry, "=")
		if name != processRoleEnv {
			continue
		}
		count++
		if entry != expected {
			t.Fatal("serving role must pass through to the existing fail-fast guard with the combined default")
		}
	}
	if count != 1 {
		t.Fatal("serving role must have exactly one explicit launch-environment binding")
	}
	migrator := compose.Services.Migration
	if migrator == nil {
		t.Fatal("migration service missing")
	}
	for _, entry := range migrator.Environment {
		name, _, _ := strings.Cut(entry, "=")
		if name == processRoleEnv {
			t.Fatal("one-shot migration must not inherit the serving-role selector")
		}
	}
}

func TestSpeedComposePassesOptionalUSDTSettingsOnlyToAdmin(t *testing.T) {
	data, err := os.ReadFile("ops/upgrade/soleapi-speed-first.compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal(err)
	}
	if compose.Services["admin"].Environment["NEWAPI_PROCESS_ROLE"] != "admin" {
		t.Fatal("missing admin service or incorrect process role")
	}
	for name, service := range compose.Services {
		for _, key := range []string{"USDT_GMPAY_ORIGIN", "USDT_GMPAY_PID", "USDT_GMPAY_SECRET", "USDT_CALLBACK_ORIGIN"} {
			value, present := service.Environment[key]
			if name == "admin" {
				if value != "${"+key+":-}" {
					t.Errorf("admin must pass through %s with an empty default", key)
				}
			} else if present {
				t.Errorf("%s must not receive %s", name, key)
			}
		}
	}
}
