package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const goroutineTestTerminationPositives = `package sample

import (
	"sync"
	"testing"
)

// fn1 is Staticcheck's SA2002 fixture.
func fn1() {
	var t *testing.T
	go func() {
		t.Fatal()
	}()
	go fn2(t)

	fn := func() {
		t.Fatal()
	}
	go fn()
}

func fn2(t *testing.T) {
	t.Fatal()
}

type suite struct{ t *testing.T }

func (s *suite) run() {
	go func() {
		s.t.Fatal("failed")
	}()
}

func many(f *testing.F, first, second bool) {
	go func() {
		if first {
			f.Fatalf("first %d", 1)
		}
		if second {
			f.Fatalf("second %d", 2)
		}
		f.Skip()
	}()
}

func helper(name string, s *suite, mu *sync.Mutex, f *testing.F) {
	_, _ = name, mu
	go func() { s.t.FailNow() }()
	go func() { f.SkipNow() }()
}

func TestSuite(t *testing.T) {
	s := suite{t: t}
	go func() { s.t.Skipf("skip %s", "it") }()
}

func TestBound(t *testing.T) {
	stop := t.SkipNow
	go stop()
}

var start = func(s *suite) {
	go func() { s.t.Fatal() }()
}
`

const goroutineTestTerminationFuzz = `package sample

import "testing"

func FuzzParse(f *testing.F) {
	f.Fuzz(func(t *testing.T, input string) {
		go func() {
			if input == "" {
				t.Fatal("empty")
			}
		}()
	})
}
`

func TestGoroutineTestTerminationReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	result := runAdoptionVetRule(
		t,
		"goroutine-test-termination",
		"go1.25",
		map[string]string{
			"sample.go": goroutineTestTerminationPositives,
			"fuzz_test.go": goroutineTestTerminationFuzz,
		},
	)
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("goroutine-test-termination load = %#v", result.LoadDiagnostics)
	}
	type expectation struct {
		file string
		statement string
		method string
	}
	want := []expectation{
		{"fuzz_test.go", "go func() {\n\t\t\tif input", "Fatal"},
		{"sample.go", "go func() {\n\t\tt.Fatal()", "Fatal"},
		{"sample.go", "go fn2(t)", "Fatal"},
		{"sample.go", "go fn()", "Fatal"},
		{"sample.go", "go func() {\n\t\ts.t.Fatal(\"failed\")", "Fatal"},
		{"sample.go", "go func() {\n\t\tif first", "Fatalf"},
		{"sample.go", "go func() {\n\t\tif first", "Skip"},
		{"sample.go", "go func() { s.t.FailNow() }()", "FailNow"},
		{"sample.go", "go func() { f.SkipNow() }()", "SkipNow"},
		{"sample.go", "go func() { s.t.Skipf", "Skipf"},
		{"sample.go", "go stop()", "SkipNow"},
		{"sample.go", "go func() { s.t.Fatal() }()", "Fatal"},
	}
	inputs := map[string]string{
		"sample.go": goroutineTestTerminationPositives,
		"fuzz_test.go": goroutineTestTerminationFuzz,
	}
	got := make([]rules.Diagnostic, 0)
	files := append([]analysis.Result(nil), result.Files...)
	sort.Slice(
		files,
		func(i, j int) bool {
			return files[i].Path < files[j].Path
		},
	)
	for _, file := range files {
		got = append(got, file.Diagnostics...)
	}
	if len(got) != len(want) {
		t.Fatalf("goroutine-test-termination diagnostics = %#v", got)
	}
	for index, diagnostic := range got {
		expected := want[index]
		input := inputs[expected.file]
		start := strings.Index(input, expected.statement)
		if start < 0 {
			t.Fatalf("missing statement %q", expected.statement)
		}
		if filepath.Base(diagnostic.Path) != expected.file ||
			diagnostic.RuleID != "goroutine-test-termination" ||
			diagnostic.MessageKey != "goroutine-test-termination" ||
			diagnostic.Message !=
				"the goroutine calls T." +
					expected.method +
					", which must be called in the same goroutine as the test" ||
			diagnostic.Help !=
				"send the failure back to the test goroutine and call " +
					expected.method +
					" there, or use t.Error, which is safe in any goroutine" ||
			diagnostic.Range.Start != start ||
			!strings.HasSuffix(input[:diagnostic.Range.End], ")") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"goroutine-test-termination diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestGoroutineTestTerminationIgnoresStaticcheckNegativesAndVetCoverage(t *testing.T) {
	t.Parallel()

	result := runAdoptionVetRule(
		t,
		"goroutine-test-termination",
		"go1.25",
		map[string]string{
			"sample.go": `package sample

import (
	"fmt"
	"testing"
)

// fn3 and fn4 are Staticcheck's SA2002 negatives.
func fn3(t *testing.T) {
	fn := func() {
		t.Fatal()
	}
	fn()
}

func fn4(t *testing.T) {
	t.Fatal()
}

type logger struct{}

func (*logger) Fatal() {}

type value struct{}

func (value) Fatal() {}

func helpers(t *testing.T, tb testing.TB, start func()) {
	var l logger
	var v value
	go func() { l.Fatal() }()
	go func() { v.Fatal() }()
	go func() { tb.Fatal() }()
	go func() { t.Error("safe") }()
	go func() {
		func() { t.Fatal() }()
	}()
	go t.Fatal()
	go fmt.Println()
	go start()
}

func TestVetReports(t *testing.T) {
	go func() { t.Fatal() }()
	stop := func() { t.FailNow() }
	go stop()
	go fn4(t)
}

func BenchmarkVetReports(b *testing.B) {
	go func() { b.Skip() }()
}

var vetStart = func(t *testing.T) {
	go func() { t.Fatal() }()
}
`,
		},
	)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("goroutine-test-termination negative result = %#v", result)
	}
}

func TestGoroutineTestTerminationHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/termination\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "testing"

func helper(t *testing.F) {
	//glippy:ignore goroutine-test-termination -- the fixture exercises the goroutine failure path
	go func() { t.Fatal() }()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "testing"

func generated(t *testing.F) { go func() { t.Fatal() }() }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "testing"

func invalid(t *testing.F) {
	var broken string = 1
	_ = broken
	go func() { t.Fatal() }()
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("goroutine-test-termination policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"goroutine-test-termination" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed goroutine-test-termination result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded goroutine-test-termination result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestGoroutineTestTerminationMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 goroutine-test-termination selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("goroutine-test-termination")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSSA ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("goroutine-test-termination metadata = %#v, found = %v", metadata, found)
	}
}

func TestGoroutineTestTerminationRejectsIncompleteContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewGoroutineTestTerminationRule().(rules.SSARule)
	if findings, err := rule.RunSSA(nil); err == nil || findings != nil {
		t.Fatalf("RunSSA(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkGoroutineTestTerminationPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/termination\n\ngo 1.25.0\n",
	)
	writeFixture(b, filepath.Join(root, "sample.go"), goroutineTestTerminationPositives)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{
			"goroutine-test-termination": rules.SeverityWarn,
		},
		SourceGoVersion: "go1.25",
	}
	load := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
	}
	b.ReportAllocs()
	for b.Loop() {
		result, runErr := runFixturePackages(context.Background(), registry, options, load)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 11 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}

func TestGoroutineTestTerminationAndVetReportEachMistakeOnce(t *testing.T) {
	t.Parallel()

	header := "package sample\n\nimport (\n\t\"sync\"\n\t\"testing\"\n)\n\nvar _ sync.Mutex\n\nfunc fn4(t *testing.T) { t.Fatal() }\n\ntype suite struct{ t *testing.T }\n"
	cases := map[string]struct {
		body string
		rule string
	}{
		"literal": {
			"func TestA(t *testing.T) {\n\tgo func() { t.Fatal() }()\n}\n",
			"testing-goroutine-call",
		},
		"local": {
			"func TestA(t *testing.T) {\n\tfn := func() { t.FailNow() }\n\tgo fn()\n}\n",
			"testing-goroutine-call",
		},
		"rangefunc": {
			"func each(yield func() bool) { yield() }\n\nfunc TestA(t *testing.T) {\n\tfor range each {\n\t\tgo func() { t.Fatal() }()\n\t}\n}\n",
			"testing-goroutine-call",
		},
		"rangefuncHelper": {
			"func each(yield func() bool) { yield() }\n\nfunc helper(s *suite) {\n\tfor range each {\n\t\tgo func() { s.t.Fatal() }()\n\t}\n}\n",
			"goroutine-test-termination",
		},
		"declared": {
			"func TestA(t *testing.T) {\n\tgo fn4(t)\n}\n",
			"testing-goroutine-call",
		},
		"alias": {
			"func TestA(t *testing.T) {\n\tstop := fn4\n\tgo stop(t)\n}\n",
			"goroutine-test-termination",
		},
		"assigned": {
			"func TestA(t *testing.T) {\n\tvar later func()\n\tlater = func() { t.Fatal() }\n\tgo later()\n}\n",
			"goroutine-test-termination",
		},
		"reassigned": {
			"func TestA(t *testing.T) {\n\tfirst := func() {}\n\tfirst = func() { t.Fatal() }\n\tgo first()\n}\n",
			"goroutine-test-termination",
		},
		"field": {
			"func TestA(t *testing.T) {\n\ts := suite{t: t}\n\tgo func() { s.t.Fatal() }()\n}\n",
			"goroutine-test-termination",
		},
		"bound": {
			"func TestA(t *testing.T) {\n\tbound := t.SkipNow\n\tgo bound()\n}\n",
			"goroutine-test-termination",
		},
		"helper": {
			"func helper(s *suite) {\n\tt := s.t\n\tgo func() { t.Fatal() }()\n}\n",
			"goroutine-test-termination",
		},
		"declaredVar": {
			"func TestA(t *testing.T) {\n\tvar fn = func() { t.Fatal() }\n\tgo fn()\n}\n",
			"testing-goroutine-call",
		},
		"nested": {
			"func TestA(t *testing.T) {\n\ts := &suite{t: t}\n\tgo s.run()\n}\n\nfunc (s *suite) run() {\n\tt := s.t\n\tgo func() { t.Fatal() }()\n}\n",
			"both",
		},
		"package": {
			"var start = func(t *testing.T) {\n\tgo func() { t.Fatal() }()\n}\n",
			"testing-goroutine-call",
		},
		"waitgroup": {
			"func TestA(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Go(func() { t.Fatal() })\n\twg.Wait()\n}\n",
			"goroutine-test-termination",
		},
		"waitgroupInSubtestInGoroutine": {
			"func TestA(t *testing.T) {\n\tgo func() {\n\t\tt.Run(\"x\", func(t *testing.T) {\n\t\t\tvar wg sync.WaitGroup\n\t\t\twg.Go(func() { t.Fatal() })\n\t\t\twg.Wait()\n\t\t})\n\t}()\n}\n",
			"goroutine-test-termination",
		},
		"waitgroupInNamedSubtestInGoroutine": {
			"func TestA(t *testing.T) {\n\tgo func() {\n\t\tbuffer := make([]byte, 1)\n\t\t_ = copy(buffer, buffer)\n\t\tsub := func(t *testing.T) {\n\t\t\tvar wg sync.WaitGroup\n\t\t\twg.Go(func() { t.Fatal() })\n\t\t\twg.Wait()\n\t\t}\n\t\tt.Run(\"x\", sub)\n\t}()\n}\n",
			"goroutine-test-termination",
		},
		"waitgroupLocalClosure": {
			"func TestA(t *testing.T) {\n\tfn := func() {\n\t\tvar wg sync.WaitGroup\n\t\twg.Go(func() { t.Fatal() })\n\t\twg.Wait()\n\t}\n\tgo fn()\n}\n",
			"testing-goroutine-call",
		},
		"waitgroupNested": {
			"func TestA(t *testing.T) {\n\tgo func() {\n\t\tvar wg sync.WaitGroup\n\t\twg.Go(func() { t.Fatal() })\n\t\twg.Wait()\n\t}()\n}\n",
			"testing-goroutine-call",
		},
	}
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/once\n\ngo 1.25.0\n")
	for name, current := range cases {
		writeFixture(t, filepath.Join(root, name, name + ".go"), header + current.body)
	}
	writeFixture(
		t,
		filepath.Join(root, "split", "split.go"),
		"package split\n\nimport \"testing\"\n\nfunc TestSplit(t *testing.T) {\n\tgo elsewhere(t)\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "split", "other.go"),
		"package split\n\nimport \"testing\"\n\nfunc elsewhere(t *testing.T) { t.Fatal() }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "remote", "remote.go"),
		"package remote\n\nimport \"testing\"\n\nfunc Helper(t *testing.T) { t.Fatal() }\n\nvar Current *testing.T\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "caller", "caller.go"),
		"package caller\n\nimport \"example.com/once/remote\"\n\nfunc run() {\n\tgo remote.Helper(remote.Current)\n}\n\nvar start = func() {\n\tt := remote.Current\n\tgo func() { t.Fatal() }()\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityWarn,
				"testing-goroutine-call": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != len(cases) + 4 {
		t.Fatalf("combined result = %#v, %v", result, err)
	}
	for _, file := range result.Files {
		name := strings.TrimSuffix(filepath.Base(file.Path), ".go")
		switch name {
		case "split":
			if len(file.Diagnostics) != 1 ||
				file.Diagnostics[0].RuleID != "testing-goroutine-call" {
				t.Fatalf("split diagnostics = %#v", file.Diagnostics)
			}
		case "remote", "other":
			if len(file.Diagnostics) != 0 {
				t.Fatalf("remote diagnostics = %#v", file.Diagnostics)
			}
		case "caller":
			content, readErr := os.ReadFile(file.Path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(file.Diagnostics) != 1 ||
				file.Diagnostics[0].RuleID != "goroutine-test-termination" ||
				!strings.HasPrefix(
					string(content[file.Diagnostics[0].Range.Start:]),
					"go func() { t.Fatal() }()",
				) {
				t.Fatalf("caller diagnostics = %#v", file.Diagnostics)
			}
		case "nested":
			// Known limitation: the vet analyzer follows run and reads its nested
			// goroutine, so both rules report this one mistake.
			if len(file.Diagnostics) != 2 ||
				file.Diagnostics[0].RuleID == file.Diagnostics[1].RuleID {
				t.Fatalf("nested diagnostics = %#v", file.Diagnostics)
			}
		default:
			if len(file.Diagnostics) != 1 ||
				file.Diagnostics[0].RuleID != cases[name].rule {
				t.Fatalf(
					"%s diagnostics = %#v, want one from %s",
					name,
					file.Diagnostics,
					cases[name].rule,
				)
			}
		}
	}
}

func TestGoroutineTestTerminationReportsRequireInGoroutines(t *testing.T) {
	t.Parallel()

	require := `package require

type TestingT interface {
	Errorf(string, ...any)
	FailNow()
}

type Assertions struct{ t TestingT }

func New(t TestingT) *Assertions { return &Assertions{t} }

func (a *Assertions) NoError(err error, _ ...any) {
	if err != nil {
		a.t.FailNow()
	}
}

func NoError(t TestingT, err error, _ ...any) {
	if err != nil {
		t.FailNow()
	}
}

func Equalf[T comparable](t TestingT, expected, actual T, _ string, _ ...any) {
	if expected != actual {
		t.FailNow()
	}
}
`
	assert := `package assert

type TestingT interface{ Errorf(string, ...any) }

type failNower interface{ FailNow() }

func NoError(t TestingT, err error, _ ...any) bool { return err == nil }

func FailNow(t TestingT, _ string, _ ...any) bool {
	t.(failNower).FailNow()
	return false
}

func FailNowf(t TestingT, _ string, _ ...any) bool { return FailNow(t, "") }

type Assertions struct{ t TestingT }

func (a *Assertions) FailNow(_ string, _ ...any) bool { return FailNow(a.t, "") }
`
	suite := `package suite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type Suite struct {
	*assert.Assertions
	t *testing.T
}

func (s *Suite) Require() *require.Assertions { return require.New(s.t) }
`
	input := `package sample

import (
	"testing"

	"sync"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

func work() error { return nil }

type checks struct{ suite.Suite }

type runner struct{}

func (runner) Go(run func()) { run() }

func helper(tb testing.TB, done chan struct{}) {
	go func() {
		require.NoError(tb, work())
		done <- struct{}{}
	}()
}

func (s *checks) run(done chan struct{}) {
	go func() {
		s.Require().NoError(work())
		done <- struct{}{}
	}()
	go func() {
		s.FailNow("stop")
		done <- struct{}{}
	}()
}

func TestMore(t *testing.T) {
	var group sync.WaitGroup
	group.Go(func() {
		require.NoError(t, work())
	})
	go require.NoError(t, work())
	go func() {
		assert.FailNow(t, "stop")
	}()
	go func() {
		assert.FailNowf(t, "stop %d", 1)
	}()
	go func() {
		check := func() { require.NoError(t, work()) }
		_ = check
	}()
	runner{}.Go(func() {
		require.NoError(t, work())
	})
	group.Wait()
}

func TestRequire(t *testing.T) {
	done := make(chan struct{}, 4)
	go func() {
		require.NoError(t, work())
		done <- struct{}{}
	}()
	r := require.New(t)
	go func() {
		r.NoError(work())
		done <- struct{}{}
	}()
	go func() {
		require.Equalf(t, 1, 1, "same")
		done <- struct{}{}
	}()
	go func() {
		assert.NoError(t, work())
		_ = require.New(t)
		done <- struct{}{}
	}()
	for range 4 {
		<-done
	}
	require.NoError(t, work())
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.25.0\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "testify", "require", "require.go"), require)
	writeFixture(t, filepath.Join(root, "testify", "assert", "assert.go"), assert)
	writeFixture(t, filepath.Join(root, "testify", "suite", "suite.go"), suite)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityWarn,
				"testing-goroutine-call": rules.SeverityWarn,
			},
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
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "sample_test.go") {
			diagnostics = file.Diagnostics
		}
	}
	want := []struct {
		name, at string
	}{
		{"require.NoError", "go func() {\n\t\trequire.NoError(tb, work())"},
		{"require.NoError", "go func() {\n\t\ts.Require()"},
		{"assert.FailNow", "go func() {\n\t\ts.FailNow"},
		{"require.NoError", "group.Go(func() {"},
		{"require.NoError", "go require.NoError"},
		{"assert.FailNow", "go func() {\n\t\tassert.FailNow(t"},
		{"assert.FailNowf", "go func() {\n\t\tassert.FailNowf"},
		{
			"require.NoError",
			"go func() {\n\t\trequire.NoError(t, work())\n\t\tdone <- struct{}{}\n\t}()\n\tr :=",
		},
		{"require.NoError", "go func() {\n\t\tr.NoError"},
		{"require.Equalf", "go func() {\n\t\trequire.Equalf"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].at)
		message := "the goroutine calls " +
			want[index].name +
			", which calls T.FailNow when the assertion fails and must be called in the same goroutine as the test"
		help := "send the result back to the test goroutine and assert there; an assert call in the goroutine must be followed by a return when it fails"
		if strings.HasPrefix(want[index].name, "assert.") {
			message = "the goroutine calls " +
				want[index].name +
				", which calls T.FailNow and must be called in the same goroutine as the test"
			help = "send the failure back to the test goroutine and fail there, or use Fail, which is safe in any goroutine, and return"
		}
		if diagnostic.RuleID != "goroutine-test-termination" ||
			diagnostic.MessageKey != "goroutine-test-testify" ||
			start < 0 ||
			diagnostic.Range.Start != start ||
			diagnostic.Message != message ||
			diagnostic.Help != help {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestGoroutineTestTerminationAndSubtestStopsParentReportWaitGroupGoOnce(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sync"
	"testing"
)

type runner struct{ Go func(func()) }

func makeStop(t *testing.T) func() { return func() {} }

func TestParent(t *testing.T) {
	t.Run("child", func(st *testing.T) {
		var other sync.WaitGroup
		other.Go(makeStop(t))
		other.Wait()
		inline := runner{Go: func(run func()) { run() }}
		inline.Go(func() {})
		var wg sync.WaitGroup
		wg.Go(func() { t.Fatal() })
		wg.Wait()
		_ = st
	})
}
`
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityWarn,
				"subtest-stops-parent": rules.SeverityWarn,
				"subtest-uses-parent-test": rules.SeverityWarn,
				"testing-goroutine-call": rules.SeverityWarn,
			},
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
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	// makeStop(t) passed to WaitGroup.Go still uses the parent.
	if len(diagnostics) != 2 ||
		diagnostics[0].RuleID != "subtest-uses-parent-test" ||
		diagnostics[0].Range.Start !=
			strings.Index(input, "makeStop(t))") + len("makeStop(") ||
		diagnostics[1].RuleID != "goroutine-test-termination" ||
		diagnostics[1].Range.Start != strings.Index(input, "wg.Go(") {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}
