package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var loopTypeCaseRuleIDs = []string{"single-iteration-loop", "unreachable-type-case"}

// assertLoopTypeCaseLines checks that a rule reports exactly the given
// 1-based lines of a single-file fixture, in order, with the given message.
func assertLoopTypeCaseLines(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	lines []int,
) {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	got := make([]int, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != ruleID || diagnostic.MessageKey != ruleID {
			t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
		}
		got = append(got, strings.Count(input[:diagnostic.Range.Start], "\n") + 1)
	}
	if !reflect.DeepEqual(got, lines) {
		t.Fatalf("%s lines = %v, want %v", ruleID, got, lines)
	}
}

func TestSingleIterationLoopReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	// Staticcheck's SA4004 fixture, followed by near misses.
	input := `package sample

func fn() {
	for {
		if true {
			println()
		}
		break
	}
	for {
		if true {
			break
		} else {
			break
		}
	}
	for range ([]int)(nil) {
		if true {
			println()
		}
		break
	}
	for range (map[int]int)(nil) {
		if true {
			println()
		}
		break
	}
	for {
		if true {
			goto Label
		}
		break
	Label:
	}
	for {
		if true {
			continue
		}
		break
	}
	for {
		if true {
			continue
		}
		break
	}
}

var z = func() {
	for {
		if true {
			println()
		}
		break
	}
}

func nearMisses(ok bool, values []int, text string, ch chan int, seq func(func(int) bool), v any) int {
	for range values {
		break
	}
	for range values {
		println()
		break
	}
Outer:
	for {
		for {
			if ok {
				println()
			}
			break Outer
		}
	}
Labeled:
	for {
		if ok {
			println()
		}
		break Labeled
	}
	for _, value := range values {
		if value > 0 {
			println()
		}
		return value
	}
	for range text {
		switch {
		}
		break
	}
	for range ch {
		select {}
		break
	}
	for range 3 {
		for range values {
		}
		break
	}
	for range seq {
		if ok {
			println()
		}
		break
	}
	for range values {
		switch v.(type) {
		}
		break
	}
	for range values {
		if ok {
			func() {
				goto done
			done:
			}()
		}
		break
	}
Skipped:
	for {
		if ok {
			continue Skipped
		}
		break
	}
Other:
	for range values {
		for {
			if ok {
				continue Other
			}
			break
		}
	}
	for {
		if ok {
			println()
		}
		continue
	}
}
`
	result := runOnePedanticRule(t, "single-iteration-loop", input)
	// Staticcheck reports lines 8, 21 and 55 of its fixture; the rest are the
	// rule's own positives.
	assertLoopTypeCaseLines(
		t,
		input,
		result,
		"single-iteration-loop",
		[]int{8, 21, 55, 81, 87, 92, 96, 101, 136},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Message != "the surrounding loop is unconditionally terminated" ||
			diagnostic.Help !=
				"move the exit into the branch that should end the loop, or replace the loop with an if" ||
			!strings.HasPrefix(text, "break") && !strings.HasPrefix(text, "return") {
			t.Fatalf("single-iteration-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestSingleIterationLoopReportsStaticcheckGenericPositives(t *testing.T) {
	t.Parallel()

	// Staticcheck's generic SA4004 fixture, followed by near misses.
	input := `package sample

func _[T map[int]int]() {
	for range (T)(nil) {
		if true {
			println()
		}
		break
	}
}

func _[K comparable, V any, M ~map[K]V]() {
	for range (M)(nil) {
		if true {
			println()
		}
		break
	}
}

func _[T []int]() {
	for range (T)(nil) {
		if true {
			println()
		}
		break
	}
}

func _[T any, S ~[]T](x S) {
	for range x {
		if true {
			println()
		}
		break
	}
}

func _[C ~chan int](x C) {
	for range x {
		if true {
			println()
		}
		break
	}
}

func _[F ~func(func(int) bool)](seq F) {
	for range seq {
		if true {
			println()
		}
		break
	}
}

func _(array [2]int, pointer *[2]int, ok bool) {
	for range array {
		if ok {
			println()
		}
		break
	}
	for range pointer {
		if ok {
			println()
		}
		break
	}
	for {
		if ok {
			println()
		}
		for {
			if ok {
				println()
			}
			break
		}
	}
}

type maps interface{ ~map[int]int }

func _[M maps](x M) {
	for range x {
		if true {
			println()
		}
		break
	}
}
`
	result := runOnePedanticRule(t, "single-iteration-loop", input)
	// Staticcheck reports lines 26 and 35 of its fixture, and also 44, 62 and
	// 68 here. It never looks at the inner loop at line 78, because the outer
	// loop has no exit; this rule judges each loop on its own.
	assertLoopTypeCaseLines(
		t,
		input,
		result,
		"single-iteration-loop",
		[]int{26, 35, 44, 62, 68, 78},
	)
}

func TestUnreachableTypeCaseReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	// Staticcheck's SA4020 fixtures, followed by near misses.
	input := `package sample

import "io"

type T struct{}

func (T) Read(b []byte) (int, error) { return 0, nil }
func (T) something() string          { return "non-exported method" }

type V error
type U error

func fn1() {
	var (
		v   interface{}
		err error
	)

	switch v.(type) {
	case io.Reader:
		println("io.Reader")
	case io.ReadCloser:
		println("io.ReadCloser")
	}

	switch v.(type) {
	case io.Reader:
		println("io.Reader")
	case T:
		println("T")
	}

	switch v.(type) {
	case io.Reader:
		println("io.Reader")
	case io.ReadCloser:
		println("io.ReadCloser")
	case T:
		println("T")
	}

	switch v.(type) {
	case io.Reader:
		println("io.Reader")
	case io.ReadCloser, T:
		println("io.ReadCloser or T")
	}

	switch v.(type) {
	case io.ReadCloser, io.Reader:
		println("io.ReadCloser or io.Reader")
	case T:
		println("T")
	}

	switch v.(type) {
	default:
		println("something else")
	case io.Reader:
		println("io.Reader")
	case T:
		println("T")
	}

	switch v.(type) {
	case interface{}:
		println("interface{}")
	case nil, T:
		println("nil or T")
	}

	switch err.(type) {
	case V:
		println("V")
	case U:
		println("U")
	}

	switch err.(type) {
	case U:
		println("U")
	case V:
		println("V")
	}
}

func fn3() {
	var (
		v   interface{}
		err error
	)

	switch v.(type) {
	case T:
		println("T")
	case io.Reader:
		println("io.Reader")
	}

	switch v.(type) {
	case io.ReadCloser:
		println("io.ReadCloser")
	case T:
		println("T")
	}

	switch v.(type) {
	case io.ReadCloser:
		println("io.ReadCloser")
	case io.Reader:
		println("io.Reader")
	}

	switch v.(type) {
	case T:
		println("T")
	}

	switch err.(type) {
	case V, U:
		println("V or U")
	case io.Reader:
		println("io.Reader")
	}

	switch v.(type) {
	default:
		println("something")
	}

	switch v.(type) {
	case interface{}:
		println("interface{}")
	case nil:
		println("nil")
	}
}

func tp1[T any](x interface{}) {
	switch x.(type) {
	case T:
	case int:
	}
}

func repeated(v any) {
	switch value := v.(type) {
	case any:
		_ = value
	case io.Reader:
	case *T:
	}
}
`
	result := runOnePedanticRule(t, "unreachable-type-case", input)
	assertLoopTypeCaseLines(
		t,
		input,
		result,
		"unreachable-type-case",
		[]int{22, 29, 36, 38, 45, 52, 61, 68, 75, 82, 150, 151, 151},
	)
	reader := "io.Reader will always match before "
	local := "example.com/pedanticexpression."
	want := []struct {
		text, pair string
	}{
		{"case io.ReadCloser:", reader + "io.ReadCloser"},
		{"case T:", reader + local + "T"},
		{"case io.ReadCloser:", reader + "io.ReadCloser"},
		{"case T:", reader + local + "T"},
		{"case io.ReadCloser, T:", reader + "io.ReadCloser"},
		{"case T:", reader + local + "T"},
		{"case T:", reader + local + "T"},
		{"case nil, T:", "interface{} will always match before " + local + "T"},
		{"case U:", local + "V will always match before " + local + "U"},
		{"case V:", local + "U will always match before " + local + "V"},
		{"case io.Reader:", "any will always match before io.Reader"},
		{"case *T:", "any will always match before *" + local + "T"},
		{"case *T:", reader + "*" + local + "T"},
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.Message != "unreachable case clause: " + want[index].pair ||
			diagnostic.Help !=
				"move this case before the interface case that matches it, or remove it" {
			t.Fatalf("unreachable-type-case diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestLoopTypeCaseRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/looptypecase\n\ngo 1.25.0\n",
	)
	body := `
import "io"

func calls(ok bool, v any) {
	for {
		if ok {
			println()
		}
		break
	}
	switch v.(type) {
	case io.Reader:
	case io.ReadCloser:
	}
}
`
	suppressed := strings.
		NewReplacer(
			"\n\t\tbreak",
			"\n\t\t//glippy:ignore single-iteration-loop -- fixture\n\t\tbreak",
			"\n\tcase io.ReadCloser:",
			"\n\t//glippy:ignore unreachable-type-case -- fixture\n\tcase io.ReadCloser:",
		).
		Replace("package sample\n" + body)
	writeFixture(t, filepath.Join(root, "suppressed.go"), suppressed)
	writeFixture(
		t,
		filepath.Join(root, "generated", "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage generated\n" + body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n" +
			strings.Replace(
				body,
				"\tfor {\n",
				"\tvar broken string = 1\n\t_ = broken\n\tfor {\n",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(loopTypeCaseRuleIDs))
	for _, ruleID := range loopTypeCaseRuleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
		t.Fatalf("loop type case result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			got := make([]string, 0, len(file.Suppressed))
			for _, suppression := range file.Suppressed {
				got = append(got, suppression.Diagnostic.RuleID)
			}
			if len(file.Diagnostics) != 0 ||
				!reflect.DeepEqual(got, loopTypeCaseRuleIDs) {
				t.Fatalf("suppressed loop type case result = %#v", file)
			}
		case "generated.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("generated loop type case result = %#v", file)
			}
		case "invalid.go":
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"typed rules ran on an ill-typed package: %#v",
					file.Diagnostics,
				)
			}
		default:
			t.Fatalf("unexpected file %q", file.Path)
		}
	}
}

func TestLoopTypeCaseRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	interests := map[string][]rules.NodeKind{
		"single-iteration-loop": {rules.NodeForStmt, rules.NodeRangeStmt},
		"unreachable-type-case": {rules.NodeTypeSwitchStmt},
	}
	for _, ruleID := range loopTypeCaseRuleIDs {
		older, err := registry.ResolveOptions(
			rules.ResolveOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
				SourceGoVersion: "go1.24",
			},
		)
		if err != nil || len(older) != 0 {
			t.Fatalf("go1.24 %s selection = %#v, %v", ruleID, older, err)
		}
		metadata, found := registry.Metadata(ruleID)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, interests[ruleID]) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestLoopTypeCaseRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	typesRules := []rules.TypesRule{
		rules.NewSingleIterationLoopRule().(rules.TypesRule),
		rules.NewUnreachableTypeCaseRule().(rules.TypesRule),
	}
	for _, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, nil) = %#v, %v", rule, findings, err)
		}
		if findings, err := rule.RunTypes(&rules.TypesContext{}, &ast.Ident{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(ident) = %#v, %v", rule, findings, err)
		}
	}
}
