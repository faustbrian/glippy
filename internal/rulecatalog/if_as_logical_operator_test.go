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

func TestIfAsLogicalOperatorReportsRestatedBooleans(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"io"
)

var errMissing = errors.New("missing")

const limit = 3

type flag bool

func valid(string) bool { return true }

func and(ready bool, input string) bool {
	if ready { return valid(input) }
	return false
}

func andElse(ready, other bool) bool {
	if ready || other { return valid("x") } else { return false }
}

func named(ready flag, other flag) flag {
	if ready { return other }
	return false
}

func found(ok bool) (bool, error) {
	if ok { return true, nil }
	return false, nil
}

func missing(ok bool, count int) (bool, int, error) {
	if ok && count > limit { return false, limit, errMissing } else { return true, limit, errMissing }
}

func atEOF(done bool) (bool, error) {
	if done { return false, io.EOF }
	return true, io.EOF
}

func notFound(found bool) (bool, error) {
	if !found { return false, nil }
	return true, nil
}

func negativeUnary(value int) (bool, error) {
	if -value > 0 { return false, nil }
	return true, nil
}

type key struct{ a, b int }

func has(key) bool { return true }

func composite(ok bool, a, b int) bool {
	if ok { return has(key{a, b}) }
	return false
}

func parenthesized(ready, other bool) bool {
	if (ready || other) { return valid("p") }
	return false
}

func multiline(first, second bool) (bool, error) {
	if first &&
		second { return true, nil }
	return false, nil
}

func calledCondition(input string) (bool, int) {
	if valid(input) { return true, limit }
	return false, limit
}

func commented(ready bool, input string) bool {
	if ready && // cache warm
		/* checked */ valid(input) {
		return valid(input + "!")
	}
	return false
}

func parenthesizedNot(x bool) (bool, error) {
	if (!x) { return false, nil }
	return true, nil
}

func received(signal chan int) (bool, string) {
	if <-signal > 0 { return true, "got" }
	return false, "got"
}

func inSwitch(kind int, ok bool) (bool, string) {
	switch kind {
	case 1:
		if ok { return true, "one" }
		return false, "one"
	}
	return false, ""
}

func inSelect(signal chan int, ok bool) bool {
	select {
	case <-signal:
		if ok { return valid("signal") }
		return false
	}
}
`
	result := runOnePedanticRule(t, "if-as-logical-operator", input)
	if len(result.Files) != 1 {
		t.Fatalf("if-as-logical-operator result = %#v", result)
	}
	want := []struct {
		condition string
		key string
		help string
	}{
		{"ready", "logical-and", "return ready && valid(input) directly"},
		{
			"ready || other",
			"logical-and",
			"return (ready || other) && valid(\"x\") directly",
		},
		{"ready", "logical-and", "return ready && other directly"},
		{"ok", "boolean-result", "return ok, nil directly"},
		{
			"ok && count > limit",
			"boolean-result",
			"return !(ok && count > limit), limit, errMissing directly",
		},
		{"done", "boolean-result", "return !done, io.EOF directly"},
		{"!found", "boolean-result", "return found, nil directly"},
		{"-value > 0", "boolean-result", "return !(-value > 0), nil directly"},
		{"ok", "logical-and", "return ok && has(key{a, b}) directly"},
		{
			"(ready || other)",
			"logical-and",
			"return (ready || other) && valid(\"p\") directly",
		},
		{"first &&\n\t\tsecond", "boolean-result", "return first && second, nil directly"},
		{"valid(input)", "boolean-result", "return valid(input), limit directly"},
		{
			"ready && // cache warm\n\t\t/* checked */ valid(input)",
			"logical-and",
			"return ready && valid(input) && valid(input + \"!\") directly",
		},
		{"(!x)", "boolean-result", "return x, nil directly"},
		{"<-signal > 0", "boolean-result", "return <-signal > 0, \"got\" directly"},
		{"ok", "boolean-result", "return ok, \"one\" directly"},
		{"ok", "logical-and", "return ok && valid(\"signal\") directly"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("if-as-logical-operator diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		expected := want[index]
		start := indexFrom(input, "if " + expected.condition + " {", searchFrom) +
			len("if ")
		if diagnostic.RuleID != "if-as-logical-operator" ||
			diagnostic.MessageKey != expected.key ||
			diagnostic.Message != "if statement restates a boolean expression" ||
			diagnostic.Help != expected.help ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.condition) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("if-as-logical-operator diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start
	}
}

func TestIfAsLogicalOperatorJoinsCRLFConditions(t *testing.T) {
	t.Parallel()

	input := strings.ReplaceAll(
		"package sample\n\nfunc run(first, second bool) (bool, error) {\n\tif first &&\n\t\tsecond {\n\t\treturn true, nil\n\t}\n\treturn false, nil\n}\n",
		"\n",
		"\r\n",
	)
	result := runOnePedanticRule(t, "if-as-logical-operator", input)
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Help != "return first && second, nil directly" {
		t.Fatalf("CRLF if-as-logical-operator result = %#v", result)
	}
}

func TestIfAsLogicalOperatorIgnoresOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

func valid(string) bool { return true }

func next() error { return nil }

func literalsOnly(ok bool) bool {
	if ok { return true }
	return false
}

func otherAlternative(ok, other bool) bool {
	if ok { return other }
	return true
}

func negatedSingle(ok, other bool) bool {
	if ok { return false }
	return other
}

func withInit(input string) bool {
	if ok := valid(input); ok { return valid(input + "!") }
	return false
}

func longerBody(ok bool, input string) bool {
	if ok {
		input += "!"
		return valid(input)
	}
	return false
}

func noReturnAfter(ok bool) bool {
	if ok { return valid("x") }
	ok = false
	return false
}

func elseIf(ok, other bool) bool {
	if ok { return valid("x") } else if other { return false }
	return false
}

func longerElse(ok bool) bool {
	if ok { return valid("x") } else {
		ok = false
		return false
	}
}

func sameLiteral(ok bool) (bool, error) {
	if ok { return true, nil }
	return true, nil
}

func differentRest(ok bool, first, second error) (bool, error) {
	if ok { return true, first }
	return false, second
}

func calledRest(ok bool) (bool, error) {
	if ok { return true, next() }
	return false, next()
}

func notLiteralFirst(ok, other bool) (bool, error) {
	if ok { return other, nil }
	return false, nil
}

func shadowed(ok bool) bool {
	false := ok
	if ok { return valid("x") }
	return false
}

func shadowedTrue(ok bool) (bool, error) {
	true := ok
	if ok { return true, nil }
	return false, nil
}

func nonBoolean(count int) int {
	if count > 0 { return count }
	return 0
}

func bare() {
	if valid("x") { return }
	return
}

func shadowedPackageName(ok bool, errors struct{ New error }) (bool, error) {
	if ok { return true, errors.New }
	return false, errors.New
}

func nestedRest(ok bool, value struct{ inner struct{ err error } }) (bool, error) {
	if ok { return true, value.inner.err }
	return false, value.inner.err
}

type flag bool

func mixedNamed(ready bool, other flag) flag {
	if ready { return other }
	return false
}

func namedSlot(ok bool) (flag, error) {
	if ok { return true, nil }
	return false, nil
}

func typeParameter[T ~bool](ok bool) (T, error) {
	if ok { return true, nil }
	return false, nil
}

func interfaceSlot(ready, other flag) any {
	if ready { return other }
	return false
}

func decode(target *int) bool { *target = 1; return true }

func orderDependent(value int) (bool, int) {
	if decode(&value) { return true, value }
	return false, value
}

func fieldRest(ok bool, value struct{ err error }) (bool, error) {
	if ok { return true, value.err }
	return false, value.err
}
`
	result := runOnePedanticRule(t, "if-as-logical-operator", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("if-as-logical-operator negative result = %#v", result)
	}
}

func TestIfAsLogicalOperatorHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/logicaloperator\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed(ok, other bool) bool {
	//glippy:ignore if-as-logical-operator -- the branch documents a protocol step
	if ok { return other }
	return false
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated(ok, other bool) bool {
	if ok { return other }
	return false
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid(ok, other bool) bool {
	var broken string = 1
	_ = broken
	if ok { return other }
	return false
}
`,
	)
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
				"if-as-logical-operator": rules.SeverityError,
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
		t.Fatalf("if-as-logical-operator policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "if-as-logical-operator" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed if-as-logical-operator result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded if-as-logical-operator result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestIfAsLogicalOperatorMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("if-as-logical-operator")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeBlockStmt,
				rules.NodeCaseClause,
				rules.NodeCommClause,
			},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("if-as-logical-operator metadata = %#v, found = %v", metadata, found)
	}
}

func TestIfAsLogicalOperatorRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewIfAsLogicalOperatorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkIfAsLogicalOperatorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"if-as-logical-operator",
		"package sample\nfunc run(ok, other bool) bool { if ok { return other }; return false }\n",
	)
}

func indexFrom(text, needle string, from int) int {
	for index := from; index + len(needle) <= len(text); index++ {
		if text[index:index + len(needle)] == needle {
			return index
		}
	}
	return -1
}
