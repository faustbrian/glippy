package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestPrintfInProcessMissesAWrapperOnlyATestFileMakes pins a documented
// limit of the in-process fact scheduler. p declares Logger, helper.Logf
// forwards to Logger.Logf, and p's external test calls helper.Logf with a
// mismatched argument. When a type implementing Logger with a printf
// wrapper is declared in p.go, helper.Logf is a wrapper and the call is
// reported. When it is declared in an internal test file, go vet still
// reports the call, since it analyzes helper against p recompiled for the
// test, but the in-process scheduler analyzes helper against the non-test
// p and reports nothing.
func TestPrintfInProcessMissesAWrapperOnlyATestFileMakes(t *testing.T) {
	t.Parallel()

	const implementation = "package p\n\nimport \"fmt\"\n\n" +
		"type fake struct{}\n\n" +
		"func (fake) Logf(format string, args ...any) { fmt.Printf(format, args...) }\n\n" +
		"var _ Logger = fake{}\n"
	for _, test := range
		[]struct {
			file string
			reported int
		}{
			{file: "p/fake.go", reported: 1},
			{file: "p/fake_internal_test.go", reported: 0},
		} {
		root := t.TempDir()
		for path, contents := range
			map[string]string{
				"go.mod": "module example.com/order\n\ngo 1.26.0\n",
				"p/p.go": "package p\n\ntype Logger interface{ Logf(format string, args ...any) }\n",
				test.file: implementation,
				"helper/helper.go": "package helper\n\nimport \"example.com/order/p\"\n\n" +
					"func Logf(l p.Logger, format string, args ...any) { l.Logf(format, args...) }\n",
				"p/p_test.go": "package p_test\n\nimport (\n\t\"testing\"\n\n" +
					"\t\"example.com/order/helper\"\n\t\"example.com/order/p\"\n)\n\n" +
					"func TestLog(t *testing.T) {\n\tvar l p.Logger\n\thelper.Logf(l, \"%d\", \"x\")\n}\n",
			} {
			writeFixture(t, filepath.Join(root, path), contents)
		}
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			t.Fatal(err)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"printf-arguments": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./p"},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var messages []string
		for _, file := range result.Files {
			if filepath.Base(file.Path) != "p_test.go" {
				continue
			}
			for _, diagnostic := range file.Diagnostics {
				messages = append(messages, diagnostic.Message)
			}
		}
		if len(messages) != test.reported {
			t.Fatalf(
				"%s: p_test.go diagnostics = %q, want %d",
				test.file,
				messages,
				test.reported,
			)
		}
	}
}
