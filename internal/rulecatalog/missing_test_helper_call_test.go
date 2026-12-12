package rulecatalog_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestMissingTestHelperCallReportsNamedHelpers(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"missing-test-helper-call",
		map[string]string{
			"go.mod": "module example.com/helpers\n\ngo 1.25.0\n",
			"sample/sample.go": "package sample\n",
			"sample/helpers_test.go": `package sample

import (
	"testing"
	"testing/synctest"
)

type suite struct{}

func assertEqual(t *testing.T, got, want int) { //@ diag
	if got != want {
		t.Fatalf("got %d, want %d", got, want)
	}
}

func requireNoError(tb testing.TB, err error) { //@ diag
	if err != nil {
		tb.Fatal(err)
	}
}

func mustSetUp(b *testing.B) { //@ diag
	b.Error("set-up failed")
}

func checkLater(t *testing.T) { //@ diag
	func() { t.FailNow() }()
}

func Assert(t *testing.T, ok bool) { //@ diag
	if !ok {
		t.Fail()
	}
}

func (suite) expectEmpty(t *testing.T, values []int) { //@ diag
	if len(values) != 0 {
		t.Errorf("values = %v", values)
	}
}

func verifyFuzz(f *testing.F) { //@ diag
	f.Fatal("unexpected")
}

func checkOneLine(t *testing.T) { t.Fatal("one line") } //@ diag

func assertHelped(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.Fatal("not ok")
	}
}

func assertLogsOnly(t *testing.T) { t.Log("nothing fails") }

func runCase(t *testing.T) { t.Fatal("any name") } //@ diag

func assertion(t *testing.T) { t.Fatal("the prefix is part of a longer word") } //@ diag

func (suite) TestLike(t *testing.T) { t.Fatal("a method, not a test") } //@ diag

func Testing(t *testing.T) { t.Fatal("a lower-case letter follows Test") } //@ diag

func Example_helper(t *testing.T) { t.Fatal("an example takes no parameters") } //@ diag

func namedBody(t *testing.T) { t.Fatal("a subtest body") }

func namedCalled(t *testing.T) { t.Fatal("also called directly") } //@ diag

func fuzzBody(t *testing.T, data []byte) { t.Fatal(data) }

func TestRuns(t *testing.T) {
	t.Run("named", namedBody)
	t.Run("called", namedCalled)
	namedCalled(t)
}

func BenchmarkRuns(b *testing.B) { b.Run("named", benchBody) }

func benchBody(b *testing.B) { b.Fatal("a sub-benchmark body") }

func FuzzRuns(f *testing.F) { f.Fuzz(fuzzBody) }

func syncBody(t *testing.T) { t.Fatal("a synctest bubble body") }

func TestSync(t *testing.T) { synctest.Test(t, syncBody) }

func assertSubtest(t *testing.T) {
	t.Run("case", func(t *testing.T) { t.Fatal("the subtest's own t") })
}

func assertUnnamed(*testing.T) {}

func assertBlank(_ *testing.T) {}

func assertNoTesting(ok bool) bool { return ok }

func TestAssert(t *testing.T) { t.Fatal("a test, not a helper") }

func BenchmarkCheck(b *testing.B) { b.Fatal("a benchmark") }

func FuzzVerify(f *testing.F) { f.Fatal("a fuzz test") }
`,
			"testutil/assert.go": `package testutil

import "testing"

func TestServer(t testing.TB) { t.Fatal("a helper in a non-test file") } //@ diag

func AssertTrue(t testing.TB, ok bool) { //@ diag
	if !ok {
		t.Fatal("not true")
	}
}
`,
		},
	)
	requireToolingFinding(
		t,
		findings,
		"sample/helpers_test.go:10",
		"assertEqual reports test failures through t but never calls t.Helper(), so a failure points at this function instead of its caller",
		"assertEqual",
	)
	requireToolingFinding(
		t,
		findings,
		"sample/helpers_test.go:16",
		"requireNoError reports test failures through tb but never calls tb.Helper(), so a failure points at this function instead of its caller",
		"requireNoError",
	)
	finding := findings["sample/helpers_test.go:10"].diagnostic
	if finding.Help != "call t.Helper() at the start of the helper" ||
		len(finding.Fixes) != 1 ||
		finding.Fixes[0].Name != "add-helper-call" ||
		finding.Fixes[0].Safety != rules.FixSuggestion ||
		len(finding.Fixes[0].Edits) != 1 ||
		finding.Fixes[0].Edits[0].NewText != "\n\tt.Helper()" {
		t.Fatalf("missing-test-helper-call fix = %#v", finding)
	}
	for source, want := range
		map[string]string{
			"package sample\n\nimport \"testing\"\n\nfunc checkOne(t *testing.T) { t.Fatal(\"x\") }\n": "{\n\tt.Helper()\n t.Fatal(",
			"package sample\n\nimport \"testing\"\n\nfunc checkNested(t *testing.T, err error) { if err != nil {\n\tt.Fatal(err)\n} }\n": "{\n\tt.Helper()\n if err != nil",
			"package sample\n\nimport \"testing\"\n\nfunc checkMany(t *testing.T) {\n\tt.Fatal(\"x\")\n}\n": "{\n\tt.Helper()\n\tt.Fatal(",
		} {
		fixed := applyToolingFixes(t, "missing-test-helper-call", source)
		if _, err := parser.ParseFile(token.NewFileSet(), "fixed.go", fixed, 0);
			err != nil || !strings.Contains(fixed, want) {
			t.Fatalf("missing-test-helper-call fixed source = %q, %v", fixed, err)
		}
	}
}

func TestMissingTestHelperCallRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewMissingTestHelperCallRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("missing-test-helper-call accepted a missing context")
	}
}

func TestMissingTestHelperCallPrefixedNamesOnly(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/helpers\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helpers_test.go"),
		`package helpers

import "testing"

func assertTrue(t *testing.T, ok bool) {
	if !ok {
		t.Fatal("not ok")
	}
}

func runCase(t *testing.T) { t.Fatal("not a helper name") }

func assertion(t *testing.T) { t.Fatal("the prefix is part of a longer word") }
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"missing-test-helper-call": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"missing-test-helper-call": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"prefixed-names-only": rules.BooleanOption(true),
					},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			names = append(names, strings.Fields(diagnostic.Message)[0])
		}
	}
	if len(names) != 1 || names[0] != "assertTrue" {
		t.Fatalf("prefixed-names-only reported %v", names)
	}
}
