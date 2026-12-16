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

// Check effective mappings after YAML merges, without consulting operator
// environment values or printing any payment configuration on failure.
func TestSplitComposeFeatureEnvironment(t *testing.T) {
	data, err := os.ReadFile("ops/upgrade/soleapi-speed-first.compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Shared   map[string]string `yaml:"x-speed-environment"`
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			EnvFile     any               `yaml:"env_file"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal("invalid split Compose environment")
	}
	const pricing = "USER_GROUP_PRICING_ENABLED"
	keys := []string{
		pricing, "CUSTOMER_INVOICE_ENABLED", "CUSTOMER_INVOICE_EPAY_MERCHANT_SCOPE",
		"CUSTOMER_INVOICE_WALLET_QUOTA_PER_CNY_CENT", "USDT_GMPAY_ORIGIN",
		"USDT_GMPAY_PID", "USDT_GMPAY_SECRET", "USDT_CALLBACK_ORIGIN",
	}
	for _, key := range keys {
		if _, ok := compose.Shared[key]; ok {
			t.Errorf("%s must not be shared with the migrator", key)
		}
	}
	roles := map[string]string{"migrate": "combined", "worker": "worker", "gateway": "gateway", "admin": "admin"}
	if len(compose.Services) != len(roles) {
		t.Fatal("review feature scope for the new split service layout")
	}
	for name, role := range roles {
		svc := compose.Services[name]
		if svc.Environment[processRoleEnv] != role || svc.EnvFile != nil {
			t.Fatalf("%s must use its declared role and explicit environment", name)
		}
		for _, key := range keys {
			want := role == "admin" || (key == pricing && name != "migrate")
			value, present := svc.Environment[key]
			if present != want || (want && value != "${"+key+":-}") {
				t.Errorf("%s: unexpected binding for %s", name, key)
			}
			for other, binding := range svc.Environment {
				if other != key && strings.Contains(binding, key) {
					t.Errorf("%s: unexpected indirect reference to %s", name, key)
				}
			}
		}
	}
}
