package main

import (
	"os"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

const examplePolicy = `version: 1
entrypoints:
  - example.com/service/cmd/service
init_packages:
  - example.com/service/internal/runtimeinit
transactions:
  - {package: database/sql, symbol: DB.BeginTx, result: 0, rollback_method: Rollback}
sensitive_sinks:
  - {package: log/slog, symbol: Logger.Log, arguments: [2], variadic_from: 3}
rules:
  lifecycle/no-init:
    status: blocking
    promotion:
      version: 1.0.0
      evidence: reviewed corpus
  security/no-unsafe:
    status: disabled
`

func TestConvertPolicyMapsStatusPromotionAndKebabKeys(t *testing.T) {
	t.Parallel()

	converted, err := ConvertPolicy(
		"analysis.yml",
		[]byte(examplePolicy),
		Target{GOOS: "linux", GOARCH: "amd64"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Version int `toml:"version"`
		Analysis map[string]any `toml:"analysis"`
		Lint struct {
			Presets []string `toml:"presets"`
			FailOn string `toml:"fail-on"`
			Rules map[string]string `toml:"rules"`
			Policy map[string]any `toml:"policy"`
		} `toml:"lint"`
	}
	if err := toml.Unmarshal(converted, &document); err != nil {
		t.Fatalf("converted TOML does not decode: %v\n%s", err, converted)
	}
	if document.Version != 1 ||
		document.Analysis["goos"] != "linux" ||
		document.Analysis["cgo-enabled"] != false ||
		document.Lint.FailOn != "error" ||
		len(document.Lint.Presets) != 0 ||
		len(document.Lint.Rules) != 27 ||
		document.Lint.Rules["lifecycle/no-init"] != "error" ||
		document.Lint.Rules["security/no-unsafe"] != "off" ||
		document.Lint.Rules["context/no-background"] != "warn" {
		t.Fatalf("converted document = %#v", document)
	}
	text := string(converted)
	for _, want := range
		[]string{
			"init-packages = ['example.com/service/internal/runtimeinit']",
			"rollback-method = 'Rollback'",
			"variadic-from = 3",
			"arguments = [2]",
			"[lint.policy.promotions.'lifecycle/no-init']",
			"evidence = 'reviewed corpus'",
			"version = '1.0.0'",
		} {
		if !strings.Contains(text, want) {
			t.Fatalf("converted TOML lacks %q:\n%s", want, text)
		}
	}
	for _, absent := range
		[]string{"init_packages", "root", "exceptions", "generated", "status"} {
		if strings.Contains(text, absent) {
			t.Fatalf("converted TOML contains %q:\n%s", absent, text)
		}
	}
}

func TestConvertPolicyRejectsUnportedFeatures(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"exceptions": "version: 1\nexceptions:\n  - {rule: security/no-unsafe, package: example.com/a, reason: abi}\n",
		"generated": "version: 1\ngenerated:\n  exclude: true\n  paths: [internal/a.gen.go]\n",
		"severity": "version: 1\nrules:\n  security/no-unsafe:\n    severity: warning\n",
		"invalid": "version: 2\n",
	}
	wants := map[string]string{
		"exceptions": "exceptions are not ported",
		"generated": "generated exclusions are not ported",
		"severity": `rule "security/no-unsafe" severity overrides are not ported`,
		"invalid": "parse go-analysis policy",
	}
	for name, input := range tests {
		_, err := ConvertPolicy(
			"analysis.yml",
			[]byte(input),
			Target{GOOS: "linux", GOARCH: "amd64"},
			[]string{"context/no-background"},
		)
		if err == nil || !strings.Contains(err.Error(), wants[name]) {
			t.Fatalf("%s: ConvertPolicy() error = %v, want %q", name, err, wants[name])
		}
	}
}

func TestConvertPolicySelectsPortedRules(t *testing.T) {
	t.Parallel()

	converted, err := ConvertPolicy(
		"analysis.yml",
		[]byte(examplePolicy),
		Target{GOOS: "linux", GOARCH: "amd64"},
		[]string{"context/no-background", "security/no-unsafe"},
	)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Lint struct {
			Rules map[string]string `toml:"rules"`
			Policy struct {
				Promotions map[string]any `toml:"promotions"`
				Entrypoints []string `toml:"entrypoints"`
			} `toml:"policy"`
		} `toml:"lint"`
	}
	if err := toml.Unmarshal(converted, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Lint.Rules) != 2 ||
		document.Lint.Rules["security/no-unsafe"] != "off" ||
		len(document.Lint.Policy.Promotions) != 0 ||
		len(document.Lint.Policy.Entrypoints) != 1 {
		t.Fatalf("selected conversion = %#v", document)
	}
}

// convertedFixture is parsed by Glippy's own configuration tests
// (internal/config/policy_converted_test.go), which proves the converter's
// output is accepted by the real parser.
const convertedFixture = "../../internal/config/testdata/policy-converted.toml"

func TestConvertPolicyMatchesTheParsedGlippyFixture(t *testing.T) {
	t.Parallel()

	converted, err := ConvertPolicy(
		"analysis.yml",
		[]byte(examplePolicy),
		Target{GOOS: "linux", GOARCH: "amd64"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("POLICYEQUIVALENCE_UPDATE") == "1" {
		if err := os.WriteFile(convertedFixture, converted, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fixture, err := os.ReadFile(convertedFixture)
	if err != nil {
		t.Fatal(err)
	}
	if string(fixture) != string(converted) {
		t.Fatalf(
			"converted policy differs from %s; rerun with POLICYEQUIVALENCE_UPDATE=1",
			convertedFixture,
		)
	}
}
