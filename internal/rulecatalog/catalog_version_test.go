package rulecatalog_test

import (
	"go/version"
	"testing"

	"github.com/faustbrian/glippy/internal/goversion"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

// TestEveryRuleCanRunOnASupportedGoVersion checks that each rule's
// [MinimumGoVersion, MaximumGoVersion) range overlaps the Go versions Glippy
// analyzes, so no registered rule is dead.
func TestEveryRuleCanRunOnASupportedGoVersion(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		minimum := "go" + metadata.MinimumGoVersion
		if version.Compare(minimum, goversion.Maximum) > 0 {
			t.Errorf(
				"%s minimum %s is newer than the supported maximum %s",
				id,
				minimum,
				goversion.Maximum,
			)
		}
		if metadata.MaximumGoVersion != "" &&
			version.Compare("go" + metadata.MaximumGoVersion, goversion.Minimum) <= 0 {
			t.Errorf(
				"%s runs only below %s, but Glippy analyzes nothing older than %s",
				id,
				metadata.MaximumGoVersion,
				goversion.Minimum,
			)
		}
	}
}
