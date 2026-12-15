package analysis_test

import (
	"context"
	"fmt"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/tools/go/ssa"

	goanalysis "golang.org/x/tools/go/analysis"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesReusesRootsAChangeDidNotReach covers a run that misses the
// whole-run cache: the rules of roots whose own files and imports are
// unchanged are not run again, their results come from the cache, and the
// result equals an uncached run.
func TestRunPackagesReusesRootsAChangeDidNotReach(t *testing.T) {
	t.Parallel()

	const module = "example.com/roots"
	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module " + module + "\n\ngo 1.26.0\n")
	write(
		"probe/probe_test.go",
		"package probe_test\nimport \"testing\"\nfunc TestProbe(t *testing.T) {}\n",
	)
	// a's finding depends on knowing that a function of leaf, another
	// root, never returns, and leaf's own findings on resolving a call
	// cycle, which must not depend on which function a asks about.
	write(
		"leaf/leaf.go",
		"package leaf\nimport \"os\"\nfunc Stop() { Y(); os.Exit(1) }\nfunc Y() { X(); Stop() }\nfunc X() { Y(); println() }\n",
	)
	write("a/a.go", "package a\nimport \"" + module + "/leaf\"\nfunc A() { leaf.Y() }\n")
	// n reads the nilability facts of r, another root.
	write(
		"r/r.go",
		"package r\ntype T struct{ X int }\nfunc Find(ok bool) *T {\n\tif ok {\n\t\treturn &T{}\n\t}\n\treturn nil\n}\n",
	)
	write(
		"n/n.go",
		"package n\nimport \"" + module + "/r\"\nfunc N() int { return r.Find(false).X }\n",
	)
	for _, name := range []string{"b", "c", "d"} {
		write(name + "/" + name + ".go", "package " + name + "\nfunc F() {}\n")
	}
	backdate(t, root)

	var mu sync.Mutex
	ran := map[string]bool{}
	// The rule reports each call of a function that never returns.
	flow := ssaRule{
		metadata: ssaMetadata("root-cache-flow"),
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			mu.Lock()
			ran[ctx.Package().Path()] = true
			mu.Unlock()
			findings := make([]rules.Finding, 0)
			for _, block := range ctx.Function().Blocks {
				for _, instruction := range block.Instrs {
					call, ok := instruction.(*ssa.Call)
					if !ok || call.Call.StaticCallee() == nil {
						continue
					}
					function, ok := call.Call.StaticCallee().Object().(*types.Func)
					if !ok || !ctx.NoReturn(function) {
						continue
					}
					range_, err := ctx.Range(ctx.Syntax())
					if err != nil {
						return nil, err
					}
					findings = append(
						findings,
						rules.Finding{
							MessageKey: "stops",
							Message: "calls " + function.Name(),
							Range: range_,
						},
					)
				}
			}
			return findings, nil
		},
	}
	upstream := *pkgfactanalyzer.Analyzer
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		return run(pass)
	}
	factOptions := analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata("root-cache-facts", rules.NodeFile, false),
		ReadOnlyAudited: true,
	}
	factOptions.Metadata.Requirement = rules.RequireTypes
	facts, err := analysis.AdaptAnalyzer(&upstream, factOptions)
	if err != nil {
		t.Fatal(err)
	}
	unscoped, err := rules.NewRegistry(facts, flow)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := unscoped.WithScopes(
		map[string]rules.Scope{
			"root-cache-facts": rules.ScopeClosure,
			"root-cache-flow": rules.ScopeClosure,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	patterns := []string{"./..."}
	tests := false
	lint := func(registry *rules.Registry, cached bool) (analysis.PackageResult, []string) {
		t.Helper()
		mu.Lock()
		clear(ran)
		mu.Unlock()
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: patterns,
				Tests: tests,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return result, slices.Sorted(maps.Keys(ran))
	}
	same := func(result, want analysis.PackageResult) bool {
		return reflect.DeepEqual(result.Files, want.Files) &&
			reflect.DeepEqual(result.RootPackagePaths, want.RootPackagePaths) &&
			reflect.DeepEqual(
				result.DependencyPackagePaths,
				want.DependencyPackagePaths,
			) &&
			reflect.DeepEqual(result.LoadDiagnostics, want.LoadDiagnostics)
	}
	check := func(name string, registry *rules.Registry, want []string) {
		t.Helper()
		partial, analyzed := lint(registry, true)
		fresh, _ := lint(registry, false)
		if !same(partial, fresh) {
			t.Fatalf(
				"%s: the run differs from an uncached run:\n%#v\n%#v",
				name,
				partial.Files,
				fresh.Files,
			)
		}
		if want != nil && !slices.Equal(analyzed, want) {
			t.Fatalf("%s: the run analyzed %v, want %v", name, analyzed, want)
		}
	}
	lint(registry, true)
	write("d/d.go", "package d\nfunc F() { _ = 1 }\n")
	backdate(t, root)
	check("an edit of d", registry, []string{module + "/d"})
	// leaf is reused while a now enters its cycle at another function.
	write("a/a.go", "package a\nimport \"" + module + "/leaf\"\nfunc A() { leaf.X() }\n")
	backdate(t, root)
	check("an edit of a", registry, []string{module + "/a"})
	write(
		"leaf/leaf.go",
		"package leaf\nimport \"os\"\nfunc Stop() { Y(); os.Exit(2) }\nfunc Y() { X(); Stop() }\nfunc X() { Y(); println() }\n",
	)
	backdate(t, root)
	check(
		"an edit of leaf, which a imports",
		registry,
		[]string{module + "/a", module + "/leaf"},
	)
	// A source modified too recently for its stamp to show a later edit,
	// as right after an editor saves it, leaves the run keyed: roots that do
	// not read it are still reused, while its own root and every root that
	// imports it are analyzed, even when it is unchanged. An unchanged run
	// still restores, since restoring checks every source's contents.
	recent := func(path string) {
		t.Helper()
		future := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(root, path), future, future); err != nil {
			t.Fatal(err)
		}
	}
	write("d/d.go", "package d\nfunc F() { _ = 2 }\n")
	recent("d/d.go")
	check("a recent edit of d", registry, []string{module + "/d"})
	write("d/d.go", "package d\nfunc F() { _ = 3 }\n")
	backdate(t, root)
	recent("leaf/leaf.go")
	check(
		"an edit of d beside a recent unchanged leaf, which a imports",
		registry,
		[]string{module + "/a", module + "/d", module + "/leaf"},
	)
	// Neither run stored a result, so the next steps start from a stored run.
	backdate(t, root)
	lint(registry, true)
	// Other patterns naming the same roots miss the whole-run cache but
	// find every root, as an unchanged run whose whole-run entry is too
	// large to store does; no root is analyzed.
	patterns = []string{module + "/..."}
	check("the same roots under other patterns", registry, []string{})
	patterns = []string{"./..."}
	// A control-flow rule reuses roots too; no-return answers do not
	// depend on which roots run rules.
	unscopedBlocks, err := rules.NewRegistry(
		controlFlowRule{
			metadata: controlFlowMetadata("root-cache-blocks"),
			// The rule reports how many blocks of each function are live,
			// which follows from which calls never return.
			run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()] = true
				mu.Unlock()
				live := 0
				for _, block := range ctx.Graph().Blocks {
					if block.Live {
						live++
					}
				}
				range_, err := ctx.Range(ctx.Function())
				if err != nil {
					return nil, err
				}
				return []rules.Finding{
					{
						MessageKey: "live",
						Message: fmt.Sprint(live),
						Range: range_,
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := unscopedBlocks.WithScopes(
		map[string]rules.Scope{"root-cache-blocks": rules.ScopeClosure},
	)
	if err != nil {
		t.Fatal(err)
	}
	lint(blocks, true)
	write("a/a.go", "package a\nimport \"" + module + "/leaf\"\nfunc A() { leaf.Y() }\n")
	backdate(t, root)
	check("an edit under a control-flow rule", blocks, []string{module + "/a"})
	// A rule that reads effect facts reuses roots too.
	effectMetadata := ssaMetadata("root-cache-effects")
	effectMetadata.RequiresEffectFacts = true
	unscopedEffects, err := rules.NewRegistry(
		ssaRule{
			metadata: effectMetadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()] = true
				mu.Unlock()
				return nil, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	effects, err := unscopedEffects.WithScopes(
		map[string]rules.Scope{"root-cache-effects": rules.ScopeClosure},
	)
	if err != nil {
		t.Fatal(err)
	}
	lint(effects, true)
	write("d/d.go", "package d\nfunc F() { _ = 5 }\n")
	backdate(t, root)
	check("an edit under an effect-fact rule", effects, []string{module + "/d"})
	write("d/d.go", "package d\nfunc F() { _ = 6 }\n")
	backdate(t, root)
	check("a second edit under an effect-fact rule", effects, []string{module + "/d"})
	// A root whose nilability the rule tier solves still exports it when
	// its results are reused, so its importers see the same facts.
	nilMetadata := ssaMetadata("root-cache-nils")
	nilMetadata.RequiresEffectFacts = true
	nilMetadata.RequiresNilabilityFacts = true
	unscopedNils, err := rules.NewRegistry(
		ssaRule{
			metadata: nilMetadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()] = true
				mu.Unlock()
				range_, err := ctx.Range(ctx.Syntax())
				if err != nil {
					return nil, err
				}
				findings := make([]rules.Finding, 0)
				for _, block := range ctx.Function().Blocks {
					for _, instruction := range block.Instrs {
						call, ok := instruction.(*ssa.Call)
						if !ok || call.Call.StaticCallee() == nil {
							continue
						}
						function, ok := call.Call.StaticCallee().Object().(*types.Func)
						if !ok {
							continue
						}
						summary, found := ctx.NilabilitySummary(function)
						findings = append(
							findings,
							rules.Finding{
								MessageKey: "summary",
								Message: fmt.Sprintf(
									"%s %t %+v",
									function.Name(),
									found,
									summary,
								),
								Range: range_,
							},
						)
					}
				}
				return findings, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	nils, err := unscopedNils.WithScopes(
		map[string]rules.Scope{"root-cache-nils": rules.ScopeClosure},
	)
	if err != nil {
		t.Fatal(err)
	}
	lint(nils, true)
	write(
		"n/n.go",
		"package n\nimport \"" + module + "/r\"\nfunc N() int { return r.Find(true).X }\n",
	)
	backdate(t, root)
	check(
		"an edit of a root that reads a reused root's nilability",
		nils,
		[]string{module + "/n"},
	)
	// A run-scoped rule reads the whole run, so nothing is reused.
	write("b/b.go", "package b\nfunc F() { _ = 2 }\n")
	backdate(t, root)
	if _, all := lint(unscoped, true); len(all) < 5 {
		t.Fatalf("with a run-scoped rule the run analyzed %v, want every root", all)
	}
	// A load problem reaches the roots that import the broken one.
	write("c/c.go", "package c\nvar _ = undefined\n")
	backdate(t, root)
	check("a broken root", registry, nil)
	// With tests, a root's test variants form one group with it.
	write("c/c.go", "package c\nfunc F() {}\n")
	write("c/c_test.go", "package c\nimport \"testing\"\nfunc TestC(t *testing.T) {}\n")
	tests = true
	backdate(t, root)
	lint(registry, true)
	write(
		"c/c_test.go",
		"package c\nimport \"testing\"\nfunc TestC(t *testing.T) { t.Log() }\n",
	)
	backdate(t, root)
	check("an edit of a test file", registry, []string{module + "/c"})
	write(
		"probe/probe_test.go",
		"package probe_test\nimport \"testing\"\nfunc TestProbe(t *testing.T) { t.Log() }\n",
	)
	backdate(t, root)
	check(
		"an edit of a directory that holds only tests",
		registry,
		[]string{module + "/probe_test"},
	)
	// File patterns choose the variants that compile each file.
	patterns = []string{
		"file=" + filepath.Join(root, "a", "a.go"),
		"file=" + filepath.Join(root, "b", "b.go"),
		"file=" + filepath.Join(root, "c", "c_test.go"),
	}
	lint(registry, true)
	write("b/b.go", "package b\nfunc F() { _ = 3 }\n")
	backdate(t, root)
	check("an edit under file patterns", registry, []string{module + "/b"})
	// Under these patterns leaf is not a root, so the effect layers load
	// it. An edit that adds an effect layer misses every group; the next
	// edit reuses them again.
	lint(effects, true)
	write("b/b.go", "package b\nimport _ \"" + module + "/r\"\nfunc F() { _ = 4 }\n")
	backdate(t, root)
	lint(effects, true)
	write("b/b.go", "package b\nimport _ \"" + module + "/r\"\nfunc F() { _ = 5 }\n")
	backdate(t, root)
	check("an edit after the effect layers changed", effects, []string{module + "/b"})
	// What a package's own tests store, or what its test variant imports,
	// does not reach the facts its importers see.
	patterns = []string{"./..."}
	write("m/m.go", "package m\nfunc New() *int { return new(int) }\n")
	write("f/f.go", "package f\nvar Shared = new(int)\nfunc Get() *int { return Shared }\n")
	write(
		"f/f_test.go",
		"package f\nimport \"testing\"\nfunc TestF(t *testing.T) { Shared = nil }\n",
	)
	write(
		"j/j.go",
		"package j\nvar Default = new(int)\nvar Other = new(int)\nfunc Get() *int { return Default }\nfunc GetOther() *int { return Other }\n",
	)
	write(
		"j/j_test.go",
		"package j\nimport (\n\t\"testing\"\n\t\"" +
			module +
			"/f\"\n\t\"" +
			module +
			"/m\"\n)\nfunc TestJ(t *testing.T) {\n\tDefault = m.New()\n\tOther = f.Get()\n}\n",
	)
	write(
		"l/l.go",
		"package l\nimport \"" +
			module +
			"/j\"\nfunc L() int { return *j.Get() + *j.GetOther() }\n",
	)
	backdate(t, root)
	lint(nils, true)
	write(
		"l/l.go",
		"package l\nimport \"" +
			module +
			"/j\"\nfunc L() int { return *j.Get() + *j.GetOther() + 1 }\n",
	)
	backdate(t, root)
	check(
		"an edit of a root whose import's test variant imports other roots",
		nils,
		[]string{module + "/l"},
	)
	write("f/f_test.go", "package f\nimport \"testing\"\nfunc TestF(t *testing.T) {}\n")
	backdate(t, root)
	check("an edit of a test file", nils, []string{module + "/f"})
	// An external test reads a reused root's facts through the copy of it
	// recompiled for the test.
	write("x/x.go", "package x\nfunc X() int { return 1 }\n")
	write(
		"x/x_internal_test.go",
		"package x\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n",
	)
	write(
		"x/x_test.go",
		"package x_test\nimport (\n\t\"testing\"\n\t\"" +
			module +
			"/y\"\n)\nfunc TestY(t *testing.T) { _ = *y.Get() }\n",
	)
	write(
		"y/y.go",
		"package y\nimport \"" +
			module +
			"/x\"\nvar Value *int\nfunc Get() *int {\n\tif x.X() > 0 {\n\t\treturn nil\n\t}\n\treturn Value\n}\n",
	)
	backdate(t, root)
	lint(nils, true)
	write(
		"x/x_internal_test.go",
		"package x\nimport \"testing\"\nfunc TestX(t *testing.T) { t.Log() }\n",
	)
	backdate(t, root)
	check(
		"an edit of a test file of a package a reused root imports",
		nils,
		[]string{module + "/x", module + "/x_test"},
	)
}
