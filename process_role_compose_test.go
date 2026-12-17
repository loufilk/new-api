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
	// Preserve the existing combined consumer selector. Dormant stream and
	// group variables from the old .env must not silently select a new queue.
	for _, key := range []string{"SPEED_BILLING_STREAM", "SPEED_BILLING_GROUP", "SPEED_BILLING_CONSUMER"} {
		expected := key
		if key != "SPEED_BILLING_CONSUMER" {
			expected += "=${NEWAPI_CONFIRMED_" + key + ":-}"
		}
		count := 0
		for _, entry := range serving.Environment {
			if name, _, _ := strings.Cut(entry, "="); name == key {
				count++
				if entry != expected {
					t.Errorf("unexpected combined binding for %s", key)
				}
			}
		}
		if count != 1 {
			t.Errorf("expected exactly one combined binding for %s", key)
		}
		for _, entry := range migrator.Environment {
			if name, _, _ := strings.Cut(entry, "="); name == key {
				t.Errorf("migrator must not select a settlement queue: %s", key)
			}
		}
	}
}

// Verify effective YAML merges without reading or logging operator values.
// These bindings do not establish the health of a queue or consumer.
func TestSplitComposeFeatureEnvironment(t *testing.T) {
	data, err := os.ReadFile("ops/upgrade/soleapi-speed-first.compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			EnvFile     any               `yaml:"env_file"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal("invalid split Compose environment")
	}
	roles := map[string]string{"migrate": "combined", "worker": "worker", "gateway": "gateway", "admin": "admin"}
	if len(compose.Services) != len(roles) {
		t.Fatal("review environment scope for new split services")
	}
	for name, role := range roles {
		svc := compose.Services[name]
		env := svc.Environment
		if env[processRoleEnv] != role || svc.EnvFile != nil {
			t.Fatalf("%s must use its declared role and explicit environment", name)
		}
		mode := "serve"
		if name == "migrate" {
			mode = "migrate"
		}
		if env["CORE_IM21_MIGRATION_MODE"] != mode || env["BILLING_MODE"] != "speed_first" || env["BILLING_HOT_SWITCH_ENABLED"] != "false" {
			t.Errorf("%s: unexpected startup mode", name)
		}
		check := func(key, binding string, want bool) {
			if value, present := env[key]; present != want || (want && value != binding) {
				t.Errorf("%s: unexpected binding for %s", name, key)
			}
		}
		for _, key := range []string{
			"CUSTOMER_INVOICE_ENABLED", "CUSTOMER_INVOICE_EPAY_MERCHANT_SCOPE", "CUSTOMER_INVOICE_WALLET_QUOTA_PER_CNY_CENT",
			"USDT_GMPAY_ORIGIN", "USDT_GMPAY_PID", "USDT_GMPAY_SECRET", "USDT_CALLBACK_ORIGIN",
		} {
			check(key, "${"+key+":-}", name == "admin")
			for other, value := range env {
				if other != key && strings.Contains(value, key) {
					t.Errorf("%s: unexpected indirect reference to %s", name, key)
				}
			}
		}
		check("USER_GROUP_PRICING_ENABLED", "${USER_GROUP_PRICING_ENABLED:-}", name != "migrate")
		check("SPEED_BILLING_STREAM", "${NEWAPI_CONFIRMED_SPEED_BILLING_STREAM:-}", name != "migrate")
		check("SPEED_BILLING_GROUP", "${NEWAPI_CONFIRMED_SPEED_BILLING_GROUP:-}", name != "migrate")
		check("SPEED_BILLING_CONSUMER", "${NEWAPI_CONFIRMED_SPEED_BILLING_CONSUMER:-settle-speed-worker-1}", name == "worker")
	}
}
