package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
)

// goAnalysisRuleIDs is the go-analysis v1.4.0 rule set (ADR 0023).
var goAnalysisRuleIDs = []string{
	"api/backend-error-boundary",
	"api/forbidden-call",
	"api/interface-naming",
	"api/interface-placement",
	"architecture/import-boundary",
	"context/blocking-api-context",
	"context/no-background",
	"context/no-stored-context",
	"domain/typed-identifier",
	"http/client-timeout",
	"http/no-default-client",
	"lifecycle/cleanup-ownership",
	"lifecycle/lock-across-call",
	"lifecycle/no-constructor-goroutine",
	"lifecycle/no-global-goroutine",
	"lifecycle/no-init",
	"lifecycle/no-process-control",
	"lifecycle/transaction-rollback",
	"lifecycle/unbounded-goroutine-fanout",
	"messaging/outbox-only",
	"money/no-float-amount",
	"observability/dynamic-label-name",
	"observability/high-cardinality-label",
	"resilience/idempotent-mutation",
	"safety/no-mutable-global",
	"security/no-unsafe",
	"security/sensitive-sink",
}

// TestParseAcceptsConvertedGoAnalysisPolicy parses the output of the
// tools/policyequivalence converter, whose own test keeps this fixture equal
// to what it produces.
func TestParseAcceptsConvertedGoAnalysisPolicy(t *testing.T) {
	t.Parallel()

	input, err := os.ReadFile(filepath.Join("testdata", "policy-converted.toml"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := config.Parse(
		"policy-converted.toml",
		input,
		config.ParseOptions{KnownRules: goAnalysisRuleIDs},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Lint.Rules) != len(goAnalysisRuleIDs) ||
		parsed.Lint.Rules["lifecycle/no-init"] != config.SeverityError ||
		parsed.Lint.Rules["security/no-unsafe"] != config.SeverityOff ||
		parsed.Lint.Rules["context/no-background"] != config.SeverityWarn ||
		parsed.Lint.FailOn != config.SeverityError ||
		len(parsed.Lint.Presets) != 0 ||
		parsed.Analysis.GOOS != "linux" ||
		parsed.Analysis.CGOEnabled ||
		parsed.Lint.Policy.Promotions["lifecycle/no-init"].Evidence != "reviewed corpus" ||
		len(parsed.Lint.Policy.Transactions) != 1 ||
		*parsed.Lint.Policy.SensitiveSinks[0].VariadicFrom != 3 {
		t.Fatalf("converted policy = %#v", parsed.Lint)
	}
}
