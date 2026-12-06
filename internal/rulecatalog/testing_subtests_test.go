package rulecatalog_test

import (
	"context"
	"go/ast"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const subtestParentInput = `package sample

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func check(tb testing.TB) {}

func TestParent(t *testing.T) {
	err := error(nil)
	t.Run("fatal", func(st *testing.T) {
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("x")
		t.FailNow()
		t.Skip()
		t.Skipf("x")
		t.SkipNow()
		require.NoError(t, err)
		t.Errorf("x")
		t.Log("x")
		check(t)
		t.Cleanup(func() {})
		_ = t.Name()
		_ = t.TempDir()
		t.Helper()
		_ = t.Failed()
		st.Fatal("own")
		require.NoError(st, err)
		go func() { t.Fatal("goroutine") }()
		parent := t
		_ = parent
	})
	t.Run("unnamed", func(*testing.T) {
		t.Fatal("x")
	})
	t.Run("shadowed", func(t *testing.T) {
		t.Fatal("own")
		t.Run("nested", func(nt *testing.T) {
			t.Fatal("middle")
		})
	})
	run := func(st *testing.T) { t.Fatal("not a literal argument") }
	t.Run("named", run)
}

func BenchmarkParent(b *testing.B) {
	b.Run("sub", func(sb *testing.B) {
		b.ResetTimer()
		b.Fatal("x")
		_ = b.N
	})
}

func helper(tb testing.TB) {
	var inner *testing.T
	inner.Run("x", func(st *testing.T) { tb.Fatal("x") })
}

var global *testing.T

func TestGlobal(t *testing.T) {
	t.Run("x", func(st *testing.T) { global.Fatal("x") })
}

type suite struct{ t *testing.T }

func (s suite) TestField(t *testing.T) {
	t.Run("x", func(st *testing.T) { s.t.Fatal("x") })
}

type fake struct{}

func (fake) Run(name string, f func(*testing.T)) {}

func TestFake(t *testing.T) {
	fake{}.Run("x", func(st *testing.T) { t.Fatal("x") })
}

func TestRequire(t *testing.T) {
	r := require.New(t)
	other := 1
	var builder strings.Builder
	pointer := &builder
	t.Run("x", func(st *testing.T) {
		r.NoError(nil)
		require.Equal(st, t, other)
		inner := require.New(st)
		inner.NoError(nil)
		t.Cleanup(func() { t.Fatal("cleanup runs on the parent") })
		_ = other
		_ = builder.Len()
		_ = pointer.Len()
	})
}

func TestRebuilt(t *testing.T) {
	var r *require.Assertions
	t.Run("x", func(st *testing.T) {
		r = require.New(st)
		r.NoError(nil)
	})
}
`

func TestSubtestStopsParentReportsParentTermination(t *testing.T) {
	t.Parallel()

	result := runTestFileRule(t, "subtest-stops-parent", subtestParentInput)
	want := []string{
		"16:t.Fatal",
		"18:t.Fatalf",
		"19:t.FailNow",
		"20:t.Skip",
		"21:t.Skipf",
		"22:t.SkipNow",
		"23:t",
		"39:t.Fatal",
		"44:t.Fatal",
		"54:b.Fatal",
		"61:tb.Fatal",
		"90:r.NoError",
	}
	assertTestFileRanges(t, subtestParentInput, result, "subtest-stops-parent", want)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Help !=
		"use the subtest's own testing parameter; FailNow and Skip must run on the goroutine of the test they stop" {
		t.Fatalf("subtest-stops-parent diagnostic = %#v", diagnostic)
	}
	for index, message := range
		map[int]string{
			0: "subtest calls Fatal on the parent test t",
			6: "subtest passes the parent test t to require.NoError",
			11: "subtest calls NoError on r, require assertions built for another test",
		} {
		if got := result.Files[0].Diagnostics[index].Message;
			got !=
				message +
					"; the subtest fails as having called FailNow on a parent test, and in a parallel subtest the test binary panics" {
			t.Fatalf("subtest-stops-parent message[%d] = %q", index, got)
		}
	}
}

func TestSubtestUsesParentTestReportsOtherUses(t *testing.T) {
	t.Parallel()

	result := runTestFileRule(t, "subtest-uses-parent-test", subtestParentInput)
	want := []string{
		"24:t.Errorf",
		"25:t.Log",
		"26:t",
		"27:t.Cleanup",
		"29:t.TempDir",
		"30:t.Helper",
		"53:b.ResetTimer",
		"91:t",
		"94:t.Cleanup",
	}
	assertTestFileRanges(t, subtestParentInput, result, "subtest-uses-parent-test", want)
	for index, message := range
		map[int]string{
			0: "subtest calls Errorf on the parent test t",
			2: "subtest passes the parent test t to a call",
			7: "subtest passes the parent test t to a call",
		} {
		if got := result.Files[0].Diagnostics[index].Message; got != message {
			t.Fatalf("subtest-uses-parent-test message[%d] = %q", index, got)
		}
	}
}

const deferParallelInput = `package sample

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

func open(tb testing.TB) *sql.DB { return nil }

func TestClosed(t *testing.T) {
	db := open(t)
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(nil)
	defer func() { srv.Close() }()
	dir, err := os.MkdirTemp("", "x")
	defer os.RemoveAll(dir)
	var mu sync.Mutex
	mu.Lock()
	defer mu.Unlock()
	unrelated := open(t)
	defer unrelated.Close()
	defer t.Log("done")
	for _, name := range []string{"a", "b"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_ = db.PingContext(ctx)
			_ = srv.URL
			_ = dir
			mu.Lock()
			local := 1
			_ = local
		})
	}
	_ = err
}

func TestTogether(t *testing.T) {
	name, db := "users", open(t)
	defer db.Close()
	conn, closeConn := open(t), func() {}
	defer closeConn()
	defer t.Logf("%v", conn)
	defer fmt.Println(name)
	defer func() { log.Printf("%v %v", name, conn) }()
	t.Run("x", func(t *testing.T) {
		t.Parallel()
		_ = name
		_ = conn
	})
}

func TestVarSpec(t *testing.T) {
	var ctx, stop = context.WithCancel(context.Background())
	defer stop()
	t.Run("x", func(t *testing.T) {
		t.Parallel()
		_ = ctx
	})
}

func TestFormattedPath(t *testing.T) {
	dir := t.TempDir()
	defer os.RemoveAll(fmt.Sprintf("%s/out", dir))
	t.Run("x", func(t *testing.T) {
		t.Parallel()
		_ = dir
	})
}

func TestErrorDoesNotLink(t *testing.T) {
	f, err := os.Open("x")
	g, err := os.Open("y")
	defer f.Close()
	defer g.Close()
	t.Run("x", func(t *testing.T) {
		t.Parallel()
		_ = err
	})
}

func TestGrouped(t *testing.T) {
	db := open(t)
	defer db.Close()
	t.Run("group", func(t *testing.T) {
		t.Run("a", func(t *testing.T) {
			t.Parallel()
			_ = db.Ping()
		})
	})
}

func TestSequential(t *testing.T) {
	db := open(t)
	defer db.Close()
	t.Run("a", func(t *testing.T) {
		_ = db.Ping()
		go func() { t.Parallel() }()
	})
	t.Run("b", func(*testing.T) { _ = db.Ping() })
}

func TestCleanup(t *testing.T) {
	db := open(t)
	t.Cleanup(func() { db.Close() })
	t.Run("a", func(t *testing.T) {
		t.Parallel()
		_ = db.Ping()
	})
}

func TestParentRun(t *testing.T) {
	db := open(t)
	t.Run("outer", func(st *testing.T) {
		defer db.Close()
		t.Run("a", func(t *testing.T) {
			t.Parallel()
			_ = db.Ping()
		})
	})
}

func helper(db *sql.DB, t *testing.T) {
	defer db.Close()
	t.Run("a", func(t *testing.T) {
		t.Parallel()
		_ = db.Ping()
	})
}

func plain(db *sql.DB) {
	defer db.Close()
}

func blank(_ *testing.T, db *sql.DB) {
	defer db.Close()
}

type fakeT struct{}

func (fakeT) Parallel() {}

func TestFakeParallel(t *testing.T) {
	db := open(t)
	defer db.Close()
	var f fakeT
	t.Run("a", func(t *testing.T) {
		f.Parallel()
		_ = db.Ping()
	})
}
`

func TestDeferBeforeParallelSubtestsReportsSharedState(t *testing.T) {
	t.Parallel()

	result := runTestFileRule(t, "defer-before-parallel-subtests", deferParallelInput)
	want := []string{
		"18:db.Close()",
		"20:cancel()",
		"22:func() { srv.Close() }()",
		"24:os.RemoveAll(dir)",
		"62:stop()",
		"71:os.RemoveAll(fmt.Sprintf(\"%s/out\", dir))",
		"131:db.Close()",
	}
	assertTestFileRanges(t, deferParallelInput, result, "defer-before-parallel-subtests", want)
	messages := []string{"db", "ctx", "srv", "dir", "ctx", "dir", "db"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"deferred call runs before the parallel subtests that use " +
				messages[index] ||
			diagnostic.Help !=
				"register it with t.Cleanup, which runs after parallel subtests finish" {
			t.Fatalf(
				"defer-before-parallel-subtests diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

const parallelStateInput = `package sample

import (
	"net/http"
	"os"
	"syscall"
	"testing"
)

var (
	mode string
	counts = map[string]int{}
	config struct{ Timeout int }
	pointer *int
	list []int
)

func pick() *int { return pointer }

func TestState(t *testing.T) {
	os.Setenv("BEFORE", "1")
	mode = "before"
	t.Parallel()
	os.Setenv("A", "1")
	os.Unsetenv("A")
	os.Clearenv()
	os.Chdir("/")
	syscall.Setenv("A", "1")
	mode = "x"
	counts["a"] = 1
	config.Timeout = 2
	*pointer = 3
	list[0] = 4
	mode += "y"
	counts["b"]++
	http.DefaultClient = nil
	*pick() = 5
	local := 1
	local = 2
	_ = local
	t.Run("sequential", func(st *testing.T) {
		os.Setenv("B", "1")
	})
	t.Run("parallel", func(st *testing.T) {
		st.Parallel()
		os.Setenv("C", "1")
	})
	_, _ = os.Getenv("A"), os.Getwd
}

func TestSequential(t *testing.T) {
	os.Setenv("A", "1")
	mode = "x"
	t.Run("a", func(t *testing.T) {
		os.Setenv("B", "1")
		t.Parallel()
		os.Chdir("/")
	})
}

func TestBranchReturns(t *testing.T) {
	if mode == "" {
		t.Parallel()
		return
	}
	os.Setenv("APP_MODE", mode)
	mode = "y"
}

func checkBranchFalls(t *testing.T, f *os.File) {
	if mode == "" {
		t.Parallel()
	}
	os.Setenv("APP_MODE", mode)
	syscall.Chdir("/")
	syscall.Fchdir(0)
	f.Chdir()
	for mode = range counts {
	}
	for _, mode = range []string{} {
	}
	for key := range counts {
		_ = key
	}
	func() {
		for mode = range counts {
		}
	}()
}

func BenchmarkState(b *testing.B) {
	os.Setenv("A", "1")
}

func helper(tb testing.TB) {
	os.Setenv("A", "1")
}
`

func TestParallelTestMutatesProcessStateReportsEnvironmentAndDirectory(t *testing.T) {
	t.Parallel()

	result := runTestFileRule(t, "parallel-test-mutates-process-state", parallelStateInput)
	want := []string{
		"24:os.Setenv(\"A\", \"1\")",
		"25:os.Unsetenv(\"A\")",
		"26:os.Clearenv()",
		"27:os.Chdir(\"/\")",
		"28:syscall.Setenv(\"A\", \"1\")",
		"42:os.Setenv(\"B\", \"1\")",
		"46:os.Setenv(\"C\", \"1\")",
		"57:os.Chdir(\"/\")",
		"74:os.Setenv(\"APP_MODE\", mode)",
		"75:syscall.Chdir(\"/\")",
		"76:syscall.Fchdir(0)",
		"77:f.Chdir()",
	}
	assertTestFileRanges(
		t,
		parallelStateInput,
		result,
		"parallel-test-mutates-process-state",
		want,
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"parallel test calls os.Setenv, which every other parallel test shares" ||
		diagnostic.Help !=
			"use t.Setenv or t.Chdir before t.Parallel, or pass the value to the code under test" {
		t.Fatalf("parallel-test-mutates-process-state diagnostic = %#v", diagnostic)
	}
}

func TestParallelTestAssignsPackageVariableReportsWrites(t *testing.T) {
	t.Parallel()

	result := runTestFileRule(t, "parallel-test-assigns-package-variable", parallelStateInput)
	want := []string{
		"29:mode",
		"30:counts[\"a\"]",
		"31:config.Timeout",
		"32:*pointer",
		"33:list[0]",
		"34:mode",
		"35:counts[\"b\"]",
		"36:http.DefaultClient",
		"78:mode",
		"80:mode",
		"86:mode",
	}
	assertTestFileRanges(
		t,
		parallelStateInput,
		result,
		"parallel-test-assigns-package-variable",
		want,
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"parallel test assigns package variable mode, racing with other parallel tests" ||
		diagnostic.Help !=
			"pass the value to the code under test, or keep the test sequential" {
		t.Fatalf("parallel-test-assigns-package-variable diagnostic = %#v", diagnostic)
	}
}

func TestTestingSubtestRulesSkipNonTestFiles(t *testing.T) {
	t.Parallel()

	for _, ruleID := range
		[]string{
			"subtest-stops-parent",
			"subtest-uses-parent-test",
			"defer-before-parallel-subtests",
			"parallel-test-mutates-process-state",
			"parallel-test-assigns-package-variable",
		} {
		input := `package sample

import (
	"os"
	"testing"
)

var mode string

func Check(t *testing.T) {
	t.Parallel()
	os.Setenv("A", "1")
	mode = "x"
	t.Run("x", func(st *testing.T) { t.Fatal("x") })
}
`
		result := runOnePedanticRule(t, ruleID, input)
		if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
			t.Fatalf("non-test %s result = %#v", ruleID, result)
		}
	}
}

func TestTestingSubtestRulesRejectInvalidInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewSubtestStopsParentRule(),
			rules.NewSubtestUsesParentTestRule(),
			rules.NewDeferBeforeParallelSubtestsRule(),
			rules.NewParallelTestMutatesProcessStateRule(),
			rules.NewParallelTestAssignsPackageVariableRule(),
		} {
		typesRule := rule.(rules.TypesRule)
		if findings, err := typesRule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil, nil) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
		if findings, err := typesRule.RunTypes(nil, &ast.File{});
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil, file) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

// runTestFileRule analyzes one _test.go file, with a stub testify require
// package, with only the given rule enabled.
func runTestFileRule(t *testing.T, ruleID string, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/subtests\n\ngo 1.25.0\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "require", "require.go"),
		"package require\n\ntype TestingT interface{ FailNow() }\n\nfunc NoError(t TestingT, err error) {\n\tif err != nil {\n\t\tt.FailNow()\n\t}\n}\n\nfunc Equal(t TestingT, expected, actual any) {}\n\ntype Assertions struct{ t TestingT }\n\nfunc New(t TestingT) *Assertions { return &Assertions{t: t} }\n\nfunc (a *Assertions) NoError(err error) { NoError(a.t, err) }\n",
	)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runOptions := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		runOptions,
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%s package load = diagnostics %#v, source problems %#v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

// assertTestFileRanges checks each diagnostic's rule, key, and source text,
// written as "line:text".
func assertTestFileRanges(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	want []string,
) {
	t.Helper()
	var got []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID || diagnostic.MessageKey != ruleID {
				t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
			}
			line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
			got = append(
				got,
				fmt.Sprintf(
					"%d:%s",
					line,
					input[diagnostic.Range.Start:diagnostic.Range.End],
				),
			)
		}
	}
	if len(result.Files) != 1 || !slices.Equal(got, want) {
		t.Fatalf("%s diagnostics = %q, want %q", ruleID, got, want)
	}
}
