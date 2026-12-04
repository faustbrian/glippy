package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestGoroutineWithoutRecoverReportsUnprotectedGoroutines(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"sync"
)

type worker struct{}

func (worker) run() {}

func process(int) {}

func cleanup() {}

func plain(jobs []int) {
	go func() {
		for _, job := range jobs {
			process(job)
		}
	}()
}

func deferredNonRecover(wait *sync.WaitGroup) {
	go func() {
		defer wait.Done()
		defer cleanup()
		process(1)
	}()
}

func nestedRecover() {
	go func() {
		defer func() {
			func() { _ = recover() }()
		}()
		process(2)
	}()
}

func conditionalRecover(enabled bool) {
	go func() {
		if enabled {
			defer func() { _ = recover() }()
		}
		process(3)
	}()
}

func named(w worker) {
	go process(4)
	go w.run()
}

func withArguments() {
	go func(value int) {
		process(value)
	}(5)
}

func laterDefer() {
	go func() {
		process(6)
		defer func() { _ = recover() }()
	}()
}

type entry struct{ name string }

func riskySetup(values map[string]*entry) {
	go func() {
		name := values["a"].name
		defer func() { _ = recover() }()
		process(len(name))
	}()
}

func deferBuiltin() {
	go func() {
		defer recover()
		process(7)
	}()
}

func catch() { _ = recover() }

func helperInsideLiteral() {
	go func() {
		defer func() { catch() }()
		process(8)
	}()
}

type box[T any] struct{}

func (box[T]) run() {}

func work[T any](T) {}

func generics(b box[int]) {
	go b.run()
	go work[int](9)
}

func mapKeys(values []int, key any) {
	go func() {
		seen := map[int]bool{values[0]: true}
		defer func() { _ = recover() }()
		process(len(seen))
	}()
	go func() {
		seen := map[any]bool{key: true}
		defer func() { _ = recover() }()
		process(len(seen))
	}()
}

type service struct{ wait sync.WaitGroup }

func (service) stop() {}

func riskyDefers(values []int, s *service) {
	go func() {
		defer process(values[0])
		defer func() { _ = recover() }()
		process(10)
	}()
	go func() {
		defer s.wait.Done()
		defer func() { _ = recover() }()
		process(11)
	}()
	go func() {
		defer s.stop()
		defer func() { _ = recover() }()
		process(12)
	}()
}

type keyed struct{ value any }

type job struct{ id int }

func recoverJob(int) { _ = recover() }

func lateFailures(closer io.Closer, key keyed, current *job) {
	go func() {
		defer closer.Close()
		defer func() { _ = recover() }()
		process(13)
	}()
	go func() {
		defer recoverJob(current.id)
		process(14)
	}()
	go func() {
		seen := map[keyed]bool{key: true}
		defer func() { _ = recover() }()
		process(len(seen))
	}()
}
`
	result := runOnePedanticRule(t, "goroutine-without-recover", input)
	want := []string{
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go process",
		"go w.run",
		"go func(value int)",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go b.run",
		"go work[int]",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
		"go func()",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("goroutine-without-recover result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		if diagnostic.RuleID != "goroutine-without-recover" ||
			diagnostic.MessageKey != "goroutine-without-recover" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			diagnostic.Message !=
				"goroutine has no deferred recover, so a panic in it terminates the process" ||
			diagnostic.Help !=
				"defer a function that recovers and reports the panic at the start of the goroutine, or suppress with the reason a crash is intended" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"goroutine-without-recover diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		searchFrom = start + len(want[index])
	}
}

func TestGoroutineWithoutRecoverIgnoresProtectedAndUnknownGoroutines(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"log"
	"sync"
)

type guard struct{}

func (guard) Recover() {}

func process(int) {}

func recoverPanic() {
	if recovered := recover(); recovered != nil {
		log.Print(recovered)
	}
}

func protect(fn func()) func() { return fn }

func handlePanic() {
	_ = recover()
}

func protectedRun() {
	defer recoverPanic()
	process(6)
}

func literal() {
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Print(recovered)
			}
		}()
		process(1)
	}()
}

func helper(g guard) {
	go func() {
		defer recoverPanic()
		process(2)
	}()
	go func() {
		defer g.Recover()
		process(3)
	}()
	go func() {
		defer handlePanic()
		process(4)
	}()
}

type catcher[T any] struct{}

func (catcher[T]) catch() { _ = recover() }

func genericHelper(c catcher[int]) {
	go func() {
		defer c.catch()
		process(5)
	}()
}

type settings struct{ name string }

func setupFirst(config settings) {
	go func() {
		var panicValue any
		started := settings{name: config.name}
		const limit = 3
		defer func() { panicValue = recover() }()
		_, _ = started, limit
		process(panicValue.(int))
	}()
}

func leadingDefers(done func()) {
	go func() {
		defer done()
		defer recover()
		defer recoverPanic()
		process(7)
	}()
}

func namedProtected() {
	go protectedRun()
}

type pool struct{}

func (*pool) release(int) {}

func safeDefers(wait *sync.WaitGroup, p *pool, name string, size int) {
	go func() {
		counts := map[string]int{"a": size, name: 1}
		keys := map[any]int{name: 1, 2: size}
		defer wait.Done()
		defer p.release(size)
		defer func() { _ = recover() }()
		process(counts[name] + keys[name])
	}()
}

func unknown(fn func(), err error) {
	go fn()
	go protect(fn)()
	go log.Print(errors.Unwrap(err))
}
`
	result := runOnePedanticRule(t, "goroutine-without-recover", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("goroutine-without-recover negative result = %#v", result)
	}
}

func TestGoroutineWithoutRecoverTestFilesAndPolicy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/goroutines\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func process() {}

func suppressed() {
	//glippy:ignore goroutine-without-recover -- a panic here is a programming error and must crash
	go func() { process() }()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "helpers.go"),
		`package sample

func guarded() {
	defer containPanic()
	process()
}

func containPanic() { _ = recover() }

func unguarded() { process() }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "starts.go"),
		`package sample

func starts() {
	go guarded()
	go unguarded()
	go func() {
		defer containPanic()
		process()
	}()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import "testing"

func TestRun(t *testing.T) {
	done := make(chan struct{})
	go func() { close(done) }()
	<-done
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated() { go func() { process() }() }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid() {
	var broken string = 1
	_ = broken
	go func() {}()
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	run := func(includeTests bool) analysis.PackageResult {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"goroutine-without-recover": rules.SeverityError,
				},
				RuleOptions: map[string]rules.OptionSet{
					"goroutine-without-recover": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"include-tests": rules.BooleanOption(
								includeTests,
							),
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
		return result
	}
	for _, includeTests := range []bool{false, true} {
		result := run(includeTests)
		if len(result.LoadDiagnostics) == 0 {
			t.Fatalf("goroutine-without-recover policy result = %#v", result)
		}
		seen := map[string]bool{}
		for _, file := range result.Files {
			name := filepath.Base(file.Path)
			seen[name] = true
			switch name {
			case "suppressed.go":
				if len(file.Diagnostics) != 0 ||
					len(file.Suppressed) != 1 ||
					file.Suppressed[0].Diagnostic.RuleID !=
						"goroutine-without-recover" ||
					file.Suppressed[0].Diagnostic.Severity !=
						rules.SeverityError {
					t.Fatalf(
						"suppressed goroutine-without-recover result = %#v",
						file,
					)
				}
			case "sample_test.go":
				if (len(file.Diagnostics) == 1) != includeTests {
					t.Fatalf(
						"include-tests=%v test file result = %#v",
						includeTests,
						file,
					)
				}
			case "helpers.go":
				if len(file.Diagnostics) != 0 {
					t.Fatalf(
						"helpers goroutine-without-recover result = %#v",
						file,
					)
				}
			case "starts.go":
				if len(file.Diagnostics) != 1 ||
					!strings.Contains(file.Path, "starts.go") ||
					file.Diagnostics[0].Range.End -
						file.Diagnostics[0].Range.Start !=
						len("go unguarded") {
					t.Fatalf(
						"cross-file goroutine-without-recover result = %#v",
						file,
					)
				}
			case "generated.go", "invalid.go":
				if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
					t.Fatalf(
						"excluded goroutine-without-recover result = %#v",
						file,
					)
				}
			default:
				t.Fatalf("unexpected policy file %q", file.Path)
			}
		}
		if !seen["sample_test.go"] || !seen["suppressed.go"] {
			t.Fatalf("goroutine-without-recover files = %#v", seen)
		}
	}
}

func TestGoroutineWithoutRecoverMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetRestriction},
			SourceGoVersion: "go1.25",
		},
	)
	if err == nil || len(selection) != 0 {
		t.Fatalf("wholesale restriction result = %#v, err = %v", selection, err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-without-recover": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 goroutine-without-recover selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("goroutine-without-recover")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeGoStmt}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
		) ||
		len(metadata.Options) != 1 ||
		metadata.Options[0].Name != "include-tests" ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("goroutine-without-recover metadata = %#v, found = %v", metadata, found)
	}
}

func TestGoroutineWithoutRecoverRejectsMissingInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewGoroutineWithoutRecoverRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkGoroutineWithoutRecoverPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"goroutine-without-recover",
		"package sample\nfunc run(work func()) {\n\tgo func() {\n\t\twork()\n\t}()\n}\n",
	)
}
