package rulecatalog_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

var typedNilMarker = regexp.MustCompile(`//@ diag\("([^"]*)"\)`)

// typedNilExtras adds cross-package propagation, a swapped comparison, and
// near misses for test files, unrestricted type parameters and stored values
// that are never nil.
var typedNilExtras = []struct {
	path string
	source string
}{
	{
		path: "producer/producer.go",
		source: `package producer

type Problem struct{ text string }

func (problem *Problem) Error() string { return problem.text }

func Find(found bool) error {
	println("not trivial")
	var problem *Problem
	if found {
		problem = &Problem{text: "found"}
	}
	return problem
}

func Wrap(found bool) error {
	return Find(found)
}

func Built() error {
	println("not trivial")
	return &Problem{text: "built"}
}

func Key[K comparable](key K) any {
	println("not trivial")
	return any(key)
}

func Closer[C interface{ Close() error }](closer C) any {
	println("not trivial")
	return any(closer)
}

func Rotate(count int) error {
	println("not trivial")
	var next error
	var current error = (*Problem)(nil)
	for index := 0; index < count; index++ {
		current, next = next, current
	}
	return current
}
`,
	},
	{
		path: "consumer/consumer.go",
		source: `package consumer

import (
	"io"

	"example.com/typednil/producer"
)

func use(found bool) {
	if err := producer.Find(found); err != nil { //@ diag("always true")
		println(err)
	}
	if err := producer.Wrap(found); nil != err { //@ diag("always true")
		println(err)
	}
	if err := producer.Built(); err != nil {
		println(err)
	}
	if producer.Key[error](nil) == nil {
		println("nil key")
	}
	if producer.Closer[io.Closer](nil) == nil {
		println("nil closer")
	}
	if producer.Rotate(1) != nil {
		println("rotated")
	}
	var value any = 0
	if nil == value { //@ diag("never true")
		println(value)
	}
}

func generic[T any](value T) bool {
	return any(value) == nil
}

func closeLate[T interface{ Close() error }](resource T) {
	if any(resource) != nil {
		_ = resource.Close()
	}
}

func numeric[N ~int | ~int64](value N) bool {
	return any(value) == nil //@ diag("never true")
}

func looped(count int) bool {
	var value any = 1
	for index := 0; index < count; index++ {
		if index > 5 {
			value = value
		}
	}
	return value == nil //@ diag("never true")
}

func merged(flag bool) bool {
	var value any = 1
	if flag {
		value = "text"
	}
	return value == nil
}

func switched() int {
	var value any = 1
	switch value {
	case nil: //@ diag("never true")
		return 0
	}
	return 1
}

func typeSwitched() int {
	var value any = 1
	switch value.(type) {
	case nil:
		return 0
	}
	return 1
}

func compared(left, right any) bool {
	return left == right
}

func dynamic(find func() error) bool {
	return find() != nil
}

func literal() bool {
	return func() error {
		println("not trivial")
		var problem *producer.Problem
		return problem
	}() != nil
}
`,
	},
	{
		path: "consumer/consumer_test.go",
		source: `package consumer

import (
	"testing"

	"example.com/typednil/producer"
)

func TestFind(t *testing.T) {
	if err := producer.Find(false); err == nil {
		t.Fatal("no error")
	}
	var pointer *int
	var value any = pointer
	if value == nil { //@ diag("never true")
		t.Fatal("nil")
	}
}
`,
	},
}

func TestImpossibleInterfaceNilComparisonMatchesStaticcheck(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/typednil\n\ngo 1.26.0\n")
	sources := make(map[string]string)
	for _, fixture := range append(typedNilFixtures, typedNilExtras...) {
		writeFixture(
			t,
			filepath.Join(root, filepath.FromSlash(fixture.path)),
			fixture.source,
		)
		sources[fixture.path] = fixture.source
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
				"impossible-interface-nil-comparison": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	got := make(map[string][]string)
	for _, file := range result.Files {
		relative, err := filepath.Rel(root, file.Path)
		if err != nil {
			t.Fatal(err)
		}
		relative = filepath.ToSlash(relative)
		source := sources[relative]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "impossible-interface-nil-comparison" {
				t.Fatalf("unexpected diagnostic %#v", diagnostic)
			}
			line := strings.Count(source[:diagnostic.Range.Start], "\n") + 1
			got[relative] = append(
				got[relative],
				formatTypedNilLine(line, diagnostic.Message),
			)
		}
	}
	want := make(map[string][]string)
	for path, source := range sources {
		for index, line := range strings.Split(source, "\n") {
			if match := typedNilMarker.FindStringSubmatch(line); match != nil {
				want[path] = append(
					want[path],
					formatTypedNilLine(index + 1, match[1]),
				)
			}
		}
	}
	for path := range sources {
		sort.Strings(got[path])
		sort.Strings(want[path])
		if strings.Join(got[path], "\n") != strings.Join(want[path], "\n") {
			t.Errorf("%s:\ngot  %q\nwant %q", path, got[path], want[path])
		}
	}
}

// formatTypedNilLine reduces a diagnostic to its line and whether it says
// the comparison is never or always true, the part Staticcheck's markers
// check.
func formatTypedNilLine(line int, message string) string {
	if strings.Contains(message, "always true") {
		return fmt.Sprintf("%04d always true", line)
	}
	return fmt.Sprintf("%04d never true", line)
}

func TestImpossibleInterfaceNilComparisonReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewImpossibleInterfaceNilComparisonRule().(rules.SSARule)
	if findings, err := rule.RunSSA(nil); err == nil || findings != nil {
		t.Fatalf("RunSSA(nil) = %#v, %v", findings, err)
	}
	input := "package sample\n\nfunc run() bool {\n\tvar value any = 1\n\treturn value == nil\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	ssaPackage, info, err := ssautil.BuildPackage(
		&types.Config{Importer: importer.Default()},
		fileSet,
		types.NewPackage("example.com/sample", "sample"),
		[]*ast.File{syntax},
		ssa.SanityCheckFunctions,
	)
	if err != nil {
		t.Fatal(err)
	}
	// The source file has another path than the parsed positions, so no
	// node maps to it.
	foreign, err := source.Load("foreign.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	typesContext := rules.NewTypesContext(
		foreign,
		syntax,
		fileSet,
		"example.com/sample",
		ssaPackage.Pkg,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	function := ssaPackage.Func("run")
	ssaContext := rules.NewSSAContext(
		typesContext,
		ssaPackage.Prog,
		ssaPackage,
		function,
		function.Syntax(),
		nil,
	)
	if findings, err := rule.RunSSA(ssaContext); err == nil || findings != nil {
		t.Fatalf("RunSSA(mismatched source) = %#v, %v", findings, err)
	}
	if _, found := ssaContext.Typedness(nil); found {
		t.Fatal("a context without effect facts returned a typedness summary")
	}
}
