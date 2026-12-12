package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const parallelismInput = `package sample

import "testing"

func TestSerialParent(t *testing.T) {
	t.Run("a", func(t *testing.T) {
		t.Parallel()
	})
}

func TestParallelParent(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a", "b"} {
		t.Run(name, func(t *testing.T) {
			_ = name
			_ = func() { runCase(t) }
		})
	}
	t.Run("unnamed", func(*testing.T) {})
}

func TestBoth(t *testing.T) {
	t.Parallel()
	t.Run("a", func(t *testing.T) {
		t.Parallel()
	})
}

func TestNoSubtests(t *testing.T) {
	_ = 1
}

func TestEnvironment(t *testing.T) {
	t.Setenv("KEY", "value")
	t.Run("a", func(t *testing.T) {
		t.Chdir(t.TempDir())
	})
}

func TestNested(t *testing.T) {
	check := func() {
		t.Run("hidden", func(t *testing.T) {})
	}
	_ = check
	go func() { t.Parallel() }()
}

func TestOtherRun(t *testing.T) {
	t.Parallel()
	other := &testing.T{}
	other.Run("x", func(t *testing.T) {})
	t.Run("named", namedSubtest)
	t.Run("literal", func(t *testing.T) {})
}

func namedSubtest(t *testing.T) {}

func TestOtherNamedRun(t *testing.T) {
	t.Parallel()
	other := &testing.T{}
	other.Run("y", namedSubtest)
	t.Run("serial", func(t *testing.T) {})
}

func TestEnvironmentParallelSubtests(t *testing.T) {
	t.Setenv("KEY", "value")
	t.Run("a", func(t *testing.T) {
		t.Parallel()
	})
}

func TestHelperSubtests(t *testing.T) {
	t.Parallel()
	t.Run("a", func(t *testing.T) {
		runCase(t)
	})
}

func runCase(t *testing.T) { t.Parallel() }

func TestTBHelper(t *testing.T) {
	t.Parallel()
	t.Run("a", func(t *testing.T) {
		check(t)
		_ = any(t)
	})
}

func check(tb testing.TB) {}

func TestVariadicHelper(t *testing.T) {
	t.Parallel()
	t.Run("a", func(t *testing.T) {
		runAll(1, t)
	})
}

func runAll(_ int, tests ...*testing.T) {}

type caseFunc func(*testing.T)

func TestNamedFuncTypeHelper(t *testing.T) {
	t.Parallel()
	var run caseFunc = runCase
	t.Run("a", func(t *testing.T) {
		run(t)
	})
}

func TestUnnamed(*testing.T) {}

func helper(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Parallel() })
}
`

func TestParallelSubtestsWithoutParallelParentReportsMismatches(t *testing.T) {
	t.Parallel()

	diagnostics := runParallelismRule(t, "parallel-subtests-without-parallel-parent")
	want := []struct {
		key, test, message, help string
	}{
		{
			"parallel-subtests-without-parallel-parent",
			"TestSerialParent",
			"the subtests of TestSerialParent call t.Parallel but TestSerialParent does not, so it still runs alone among the package's tests",
			"call t.Parallel at the start of the test as well",
		},
		{
			"parallel-parent-without-parallel-subtests",
			"TestParallelParent",
			"TestParallelParent calls t.Parallel but none of its subtests does, so they run one after another",
			"call t.Parallel at the start of each subtest that can run in parallel",
		},
		{
			"parallel-parent-without-parallel-subtests",
			"TestOtherNamedRun",
			"TestOtherNamedRun calls t.Parallel but none of its subtests does, so they run one after another",
			"call t.Parallel at the start of each subtest that can run in parallel",
		},
		{
			"parallel-parent-without-parallel-subtests",
			"TestTBHelper",
			"TestTBHelper calls t.Parallel but none of its subtests does, so they run one after another",
			"call t.Parallel at the start of each subtest that can run in parallel",
		},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(parallelismInput, want[index].test)
		if diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != start ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestMissingParallelTestReportsSerialTestsAndSubtests(t *testing.T) {
	t.Parallel()

	diagnostics := runParallelismRule(t, "missing-parallel-test")
	type expectation struct {
		key string
		start int
	}
	subtest := func(test string) int {
		offset := strings.Index(parallelismInput, test)
		return offset + strings.Index(parallelismInput[offset:], "func(t *testing.T)")
	}
	want := []expectation{
		{"missing-parallel-test", strings.Index(parallelismInput, "TestSerialParent")},
		{"missing-parallel-subtest", subtest("TestParallelParent")},
		{
			"missing-parallel-subtest",
			strings.Index(parallelismInput, "func(*testing.T) {}"),
		},
		{"missing-parallel-test", strings.Index(parallelismInput, "TestNoSubtests")},
		{"missing-parallel-test", strings.Index(parallelismInput, "TestNested")},
		{
			"missing-parallel-subtest",
			strings.Index(parallelismInput, "func(t *testing.T) {})\n}"),
		},
		{"missing-parallel-subtest", subtest("TestOtherNamedRun")},
		{"missing-parallel-subtest", subtest("TestHelperSubtests")},
		{"missing-parallel-subtest", subtest("TestTBHelper")},
		{"missing-parallel-subtest", subtest("TestVariadicHelper")},
		{"missing-parallel-subtest", subtest("TestNamedFuncTypeHelper")},
		{"missing-parallel-test", strings.Index(parallelismInput, "TestUnnamed")},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != want[index].start {
			t.Fatalf("diagnostic[%d] = %#v, want %#v", index, diagnostic, want[index])
		}
	}
	if diagnostics[0].Message !=
		"TestSerialParent does not call t.Parallel, so it runs alone among the package's tests" ||
		diagnostics[0].Help !=
			"call t.Parallel at the start of the test, or suppress the finding with the reason it must run alone" ||
		diagnostics[1].Message !=
			"this subtest does not call t.Parallel, so it runs one after another with its siblings" ||
		diagnostics[1].Help !=
			"call t.Parallel at the start of the subtest, or suppress the finding with the reason it must run alone" {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestParallelismRulesRequireTypes(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewParallelSubtestsWithoutParallelParentRule(),
			rules.NewMissingParallelTestRule(),
		} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, nil); err == nil {
			t.Fatalf("%s RunTypes(nil, nil) error = nil", rule.Metadata().ID)
		}
	}
}

func runParallelismRule(t *testing.T, ruleID string) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(t, filepath.Join(root, "sample_test.go"), parallelismInput)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "sample_test.go") {
			return file.Diagnostics
		}
	}
	return nil
}
