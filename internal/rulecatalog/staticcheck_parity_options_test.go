package rulecatalog_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

var parityOptionPattern = regexp.MustCompile(`(?m)^\t"([a-z0-9/-]+)": ("(?:[^"\\]|\\.)*"),$`)

// TestStaticcheckParityOptionsAreValidGlippyConfiguration keeps the rule
// options that the staticcheck.conf migration and the parity harness write
// in step with the registered option schemas, which the tools module cannot
// import.
func TestStaticcheckParityOptionsAreValidGlippyConfiguration(t *testing.T) {
	t.Parallel()

	source, err := os.ReadFile(
		filepath.Join("..", "..", "tools", "staticcheckparity", "config.go"),
	)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(source), "var parityOptions = map[string]string{\n")
	end := strings.Index(string(source)[start:], "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("tools/staticcheckparity/config.go has no parityOptions map")
	}
	matches := parityOptionPattern.FindAllStringSubmatch(string(source)[start:start + end], -1)
	if len(matches) == 0 {
		t.Fatal("parityOptions has no entries")
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	options := config.ParseOptions{
		KnownRules: registry.IDs(),
		RuleOptions: registry.OptionSchemas(),
	}
	for _, match := range matches {
		block, err := strconv.Unquote(match[2])
		if err != nil {
			t.Fatalf("parityOptions[%q] = %s: %v", match[1], match[2], err)
		}
		input := "version = 1\n\n[lint.rules]\n" +
			strconv.Quote(match[1]) +
			" = \"warn\"\n\n[lint.rule-options." +
			strconv.Quote(match[1]) +
			"]\n" +
			block
		if _, err := config.Parse("glippy.toml", []byte(input), options); err != nil {
			t.Errorf("parityOptions[%q] is not valid configuration: %v", match[1], err)
		}
	}
}
