package rulecatalog

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestUnusedStructWriteRunRequiresIncludeTests(t *testing.T) {
	t.Parallel()

	_, err := unusedStructWriteRun(rules.NewOptionSet(nil))
	if err == nil || err.Error() != "unused-struct-write requires the include-tests option" {
		t.Fatalf("missing option error = %v", err)
	}
}
