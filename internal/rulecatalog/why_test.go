package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
)

func TestEveryCatalogRuleSaysWhyItMatters(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		if metadata.Why == "" {
			t.Errorf("%s has no why line", id)
		}
	}
}
