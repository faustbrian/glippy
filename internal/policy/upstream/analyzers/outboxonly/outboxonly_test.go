package outboxonly_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/outboxonly"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analyzer, err := outboxonly.New(
		outboxonly.Options{RelayPackages: []string{"relay", "relaytree/..."}},
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	results := analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"app",
		"relay",
		"relay/worker",
		"relaytree/child",
		"github.com/faustbrian/go-kafka/v2",
		"github.com/faustbrian/go-rabbitmq-streams",
		"github.com/faustbrian/go-transactional-outbox/v2/adapters/gokafka",
	)
	for _, result := range results {
		for _, diagnostic := range result.Diagnostics {
			if len(diagnostic.SuggestedFixes) != 0 {
				t.Errorf(
					"diagnostic %q offers unproven suggested fixes",
					diagnostic.Message,
				)
			}
		}
	}
}

func TestUnconfiguredAnalyzerReportsRelayPackages(t *testing.T) {
	t.Parallel()

	results := analysistest.Run(
		&recordingT{},
		analysistest.TestData(),
		outboxonly.Analyzer,
		"relay",
		"relaytree/child",
	)
	for _, result := range results {
		if len(result.Diagnostics) != 1 {
			t.Fatalf(
				"%s diagnostics = %d, want 1 without relay configuration",
				result.Pass.Pkg.Path(),
				len(result.Diagnostics),
			)
		}
	}
}

func TestNewRejectsInvalidRelayPackages(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		"empty": {""},
		"wildcard": {"example.com/*"},
		"unclean": {"example.com/relay/"},
		"absolute": {"/example.com/relay"},
		"dot": {"."},
		"inner tree": {"example.com/.../relay"},
		"overlap": {"example.com/relay/...", "example.com/relay/worker"},
		"duplicate": {"example.com/relay", "example.com/relay"},
	}
	for name, packages := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analyzer, err := outboxonly.New(
					outboxonly.Options{RelayPackages: packages},
				)
				if err == nil || analyzer != nil {
					t.Fatalf(
						"New(%q) = %v, %v; want error",
						packages,
						analyzer,
						err,
					)
				}
				if !strings.Contains(err.Error(), "outbox relay package") {
					t.Fatalf("New(%q) error = %v", packages, err)
				}
			},
		)
	}
}

func TestRuleMetadata(t *testing.T) {
	t.Parallel()

	if err := outboxonly.Rule.Validate(); err != nil {
		t.Fatalf("Rule.Validate() error = %v", err)
	}
	if outboxonly.Rule.ID != "messaging/outbox-only" {
		t.Fatalf("Rule.ID = %q", outboxonly.Rule.ID)
	}
	if outboxonly.Analyzer == nil || outboxonly.Analyzer.Name != "outboxonly" {
		t.Fatalf("Analyzer = %#v", outboxonly.Analyzer)
	}
}

// recordingT lets a test inspect diagnostics without analysistest failing on
// unexpected findings.
type recordingT struct{}

func (*recordingT) Errorf(string, ...any) {}
