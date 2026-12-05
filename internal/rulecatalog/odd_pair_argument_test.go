package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// staticcheckEvenSliceFixture is Staticcheck's SA5012 fixture with its
// expectation comments kept: each "//@ diag" line must be reported.
const staticcheckEvenSliceFixture = "package pkg\n\nimport \"strings\"\n\nfunc fnVariadic(s string, args ...interface{}) { //@ fact(args, \"needs even elements\")\n\tif len(args)%2 != 0 {\n\t\tpanic(\"I'm one of those annoying logging APIs\")\n\t}\n}\n\nfunc fnSlice(s string, args []interface{}) { //@ fact(args, \"needs even elements\")\n\tif len(args)%2 != 0 {\n\t\tpanic(\"I'm one of those annoying logging APIs\")\n\t}\n}\n\nfunc fnIndirect(s string, args ...interface{}) { //@ fact(args, \"needs even elements\")\n\tfnSlice(s, args)\n}\n\nfunc fn2(bleh []interface{}, arr1 [3]interface{}) { //@ fact(bleh, \"needs even elements\")\n\tfnVariadic(\"%s\", 1, 2, 3) //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\targs := []interface{}{1, 2, 3}\n\tfnVariadic(\"\", args...)     //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\tfnVariadic(\"\", args[:1]...) //@ diag(re`variadic argument \"args\".+ but has 1 elements`)\n\tfnVariadic(\"\", args[:2]...)\n\tfnVariadic(\"\", args[0:1]...) //@ diag(re`variadic argument \"args\".+ but has 1 elements`)\n\tfnVariadic(\"\", args[0:]...)  //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\tfnVariadic(\"\", args[:]...)   //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\tfnVariadic(\"\", bleh...)\n\tfnVariadic(\"\", bleh[:1]...)  //@ diag(re`variadic argument \"args\".+ but has 1 elements`)\n\tfnVariadic(\"\", bleh[0:1]...) //@ diag(re`variadic argument \"args\".+ but has 1 elements`)\n\tfnVariadic(\"\", bleh[0:]...)\n\tfnVariadic(\"\", bleh[:]...)\n\tfnVariadic(\"\", bleh)                      //@ diag(re`variadic argument \"args\".+ but has 1 elements`)\n\tfnVariadic(\"\", make([]interface{}, 3)...) //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\tfnVariadic(\"\", make([]interface{}, 4)...)\n\tvar arr2 [3]interface{}\n\tfnVariadic(\"\", arr1[:]...) //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\tfnVariadic(\"\", arr2[:]...) //@ diag(re`variadic argument \"args\".+ but has 3 elements`)\n\n\tfnSlice(\"\", []interface{}{1, 2, 3}) //@ diag(re`argument \"args\".+ but has 3 elements`)\n\tfnSlice(\"\", []interface{}{1, 2, 3, 4})\n\n\tfnIndirect(\"%s\", 1, 2, 3) //@ diag(re`argument \"args\".+ but has 3 elements`)\n\tfnIndirect(\"%s\", 1, 2)\n\n\tstrings.NewReplacer(\"one\") //@ diag(re`variadic argument \"oldnew\".+ but has 1 elements`)\n\tstrings.NewReplacer(\"one\", \"two\")\n}\n\nfunc fn3() {\n\targs := []interface{}{\"\"}\n\tif true {\n\t\tfnSlice(\"\", args) //@ diag(`but has 1 element`)\n\t}\n}\n"

func TestOddPairArgumentMatchesStaticcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"odd-pair-argument",
		map[string]string{"pkg.go": staticcheckEvenSliceFixture},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("odd-pair-argument lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestOddPairArgumentLearnsAcrossPackagesAndMethods(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"pairs/pairs.go": `package pairs

type Logger struct{}

func (Logger) With(fields ...any) Logger {
	if len(fields)%2 == 1 {
		panic("odd fields")
	}
	return Logger{}
}

func Map[K comparable](values ...K) map[K]K {
	if 0 != len(values)%2 {
		message := "odd values"
		panic(message)
	}
	return nil
}

func Forward(fields ...any) {
	Logger{}.With(fields...)
}
`,
		"use/use.go": `package use

import (
	"strings"

	"example.com/annotated/pairs"
)

var replacer = strings.NewReplacer("a", "b", "c") //@ diag package-level initializer

type keyed interface{ With(fields ...any) pairs.Logger }

func use(log pairs.Logger, k keyed, extra []any) {
	log.With("a", 1, "b") //@ diag method
	pairs.Logger.With(log, "a") //@ diag method expression receiver comes first
	pairs.Map("a", "b", "c") //@ diag generic
	pairs.Map[int](1, 2)
	pairs.Forward("a") //@ diag forwarded through another package
	k.With("a")
	log.With(extra...)
	log.With([]any{2: "x"}...) //@ diag keyed literal has three elements
	log.With([]any{3: "x"}...)
	grown := []any{"a"}
	grown = append(grown, 1)
	log.With(grown...)
	addressed := []any{"a"}
	use2(&addressed)
	log.With(addressed...)
	grownByMethod := fields{"a"}
	grownByMethod.add(1)
	log.With(grownByMethod...)
	fixed := [3]any{}
	log.With(fixed[1:]...)
	log.With(fixed[:]...) //@ diag array slice
	func() {
		log.With("closure") //@ diag inside a function literal
	}()
	log.With(pair()...)
}

func use2(*[]any) {}

type fields []any

func (f *fields) add(value any) { *f = append(*f, value) }

func pair() []any { return nil }
`,
	}
	got, want, messages := runAnnotatedRule(t, "odd-pair-argument", files)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("odd-pair-argument lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"use/use.go:9": `variadic argument "oldnew" of strings.NewReplacer needs an even number of elements, but has 3 | "a"`,
			"use/use.go:14": `variadic argument "fields" of Logger.With needs an even number of elements, but has 3 | "a"`,
			"use/use.go:15": `variadic argument "fields" of Logger.With needs an even number of elements, but has 1 | "a"`,
			"use/use.go:16": `variadic argument "values" of pairs.Map needs an even number of elements, but has 3 | "a"`,
			"use/use.go:21": `variadic argument "fields" of Logger.With needs an even number of elements, but has 3 | []any{2: "x"}`,
		} {
		if messages[key] != message {
			t.Fatalf(
				"odd-pair-argument %s = %q, want %q (%v)",
				key,
				messages[key],
				message,
				messages,
			)
		}
	}
}

func TestOddPairArgumentLearnsOnlyChecksOnEveryPath(t *testing.T) {
	t.Parallel()

	input := `package pkg

func early(fields ...any) {
	if fields == nil {
		return
	}
	if len(fields)%2 != 0 {
		panic("odd")
	}
}

func nested(fields ...any) {
	{
		if len(fields)%2 != 0 {
			panic("odd")
		}
	}
}

func soft(fields ...any) error {
	if len(fields)%2 != 0 {
		return nil
	}
	return nil
}

func branching(fields ...any) {
	if len(fields)%2 != 0 {
		if fields != nil {
			panic("odd")
		}
	}
}

func reassigned(fields ...any) {
	fields = append(fields, nil)
	if len(fields)%2 != 0 {
		panic("odd")
	}
}

func checked(fields ...any) {
	if len(fields)%2 != 0 {
		panic("odd")
	}
}

func shortCircuit(ok bool, fields ...any) {
	_ = ok && forward(fields...)
}

func deferred(fields ...any) {
	defer checked(fields...)
}

func forward(fields ...any) bool {
	checked(fields...)
	return true
}

func afterLoop(fields ...any) {
	for range 3 {
		if fields == nil {
			return
		}
	}
	checked(fields...)
}

func use() {
	early("a")
	nested("a")
	soft("a")
	branching("a")
	reassigned("a")
	shortCircuit(true, "a")
	deferred("a")
	afterLoop("a")
	forward("a") //@ diag
	checked("a", "b", "c") //@ diag
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"odd-pair-argument",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("odd-pair-argument lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestOddPairArgumentMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("odd-pair-argument")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.Requirement != rules.RequireTypes ||
		!metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("odd-pair-argument metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewOddPairArgumentRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %v, %v", findings, err)
	}
}

func BenchmarkOddPairArgumentPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"odd-pair-argument",
		"package sample\nimport \"strings\"\nfunc pairs(values ...string) {\n\tif len(values)%2 != 0 {\n\t\tpanic(\"odd\")\n\t}\n}\nfunc Run() {\n\tpairs(\"a\")\n\t_ = strings.NewReplacer(\"a\", \"b\")\n}\n",
	)
}

// A native rule that needs dependency syntax makes the package load keep
// every dependency's sources; dependency-fact analyzers in the same run, such
// as printf-arguments and missing-sum-type-case, must still validate their
// reloaded roots (DEVELOP-6557).
func TestOddPairArgumentRunsBesideDependencyFactAnalyzers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/facts\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nfunc Run() {\n\tfmt.Printf(\"%d\\n\", \"x\")\n\t_ = strings.NewReplacer(\"a\")\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"odd-pair-argument": rules.SeverityWarn,
				"printf-arguments": rules.SeverityWarn,
				"missing-sum-type-case": rules.SeverityWarn,
				"unused-interface-or-generic": rules.SeverityWarn,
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
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, diagnostic.RuleID)
		}
	}
	slices.Sort(got)
	if !reflect.DeepEqual(got, []string{"odd-pair-argument", "printf-arguments"}) {
		t.Fatalf("rules reported = %v", got)
	}
}
