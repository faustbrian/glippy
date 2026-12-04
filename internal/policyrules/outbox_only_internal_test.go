package policyrules

import (
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy"
)

// TestOutboxOnlyPolicyReproducesUpstreamFindings runs the copied upstream
// fixtures, which include broker module stubs, through the
// outbox-relay-packages mapping.
func TestOutboxOnlyPolicyReproducesUpstreamFindings(t *testing.T) {
	t.Parallel()

	analyzer, err := definitionFor(
		t,
		"messaging/outbox-only",
	).construct(policy.Policy{OutboxRelayPackages: []string{"relay", "relaytree/..."}})
	if err != nil {
		t.Fatal(err)
	}
	testdata, err := filepath.Abs(
		filepath.Join("..", "policy", "upstream", "analyzers", "outboxonly", "testdata"),
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		testdata,
		analyzer,
		"app",
		"relay",
		"relay/worker",
		"relaytree/child",
		"github.com/faustbrian/go-kafka/v2",
		"github.com/faustbrian/go-rabbitmq-streams",
		"github.com/faustbrian/go-transactional-outbox/v2/adapters/gokafka",
	)
}

// definitionFor returns the ported rule definition with the given ID.
func definitionFor(t *testing.T, ruleID string) definition {
	t.Helper()
	for _, current := range definitions {
		if current.rule.ID == ruleID {
			return current
		}
	}
	t.Fatalf("no policy rule definition %q", ruleID)
	return definition{}
}
