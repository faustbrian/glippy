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

var misusedAPIRuleIDs = []string{
	"invalid-utf8-cutset",
	"writer-modifies-buffer",
	"timer-reset-result",
}

func TestInvalidUTF8CutsetReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

func fn(dynamic string) {
	println(strings.Trim("\x80test\xff", "\xff"))
	println(strings.Trim("foo", "bar"))

	s := "\xff"
	if true {
		s = ""
	}
	println(strings.Trim("", s))
	_ = strings.TrimLeft("x", "\xfe")
	_ = strings.TrimRight("x", "a\xc3")
	_ = strings.IndexAny("x", "\x80")
	_ = strings.LastIndexAny("x", "\x81")
	_ = strings.ContainsAny("x", "\x82")
	_ = strings.TrimPrefix("x", "\xff")
	_ = strings.Trim("x", "ä")
	_ = strings.Trim("x", dynamic)
}
`
	result := runOnePedanticRule(t, "invalid-utf8-cutset", input)
	want := []string{`"\xff")`, `"\xfe"`, `"a\xc3"`, `"\x80")`, `"\x81"`, `"\x82"`}
	names := []string{
		"Trim",
		"TrimLeft",
		"TrimRight",
		"IndexAny",
		"LastIndexAny",
		"ContainsAny",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("invalid-utf8-cutset result = %#v", result)
	}
	searchFrom := strings.Index(input, "func fn")
	for index, diagnostic := range result.Files[0].Diagnostics {
		text := strings.TrimSuffix(want[index], ")")
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		if diagnostic.RuleID != "invalid-utf8-cutset" ||
			diagnostic.Message !=
				"argument to strings." +
					names[index] +
					" is not a valid UTF-8 encoded string" ||
			diagnostic.Help !=
				"write the characters as valid UTF-8, or compare bytes directly, for example with strings.IndexByte or a byte loop" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(text) {
			t.Fatalf("invalid-utf8-cutset diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(text)
	}
}

func TestWriterModifiesBufferReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

type T1 struct{}
type T2 struct{}
type T3 struct{}
type T4 struct{}
type T5 struct{}
type T6 struct{}
type T7 struct{}
type T8 struct{}
type T9 struct{}

type Bytes []byte

type AliasByte = byte
type AliasByteSlice = []byte
type AliasInt = int
type AliasError = error

func (T1) Write(b []byte) (int, error) {
	b = append(b, '\n')
	_ = b
	return 0, nil
}

func (T2) Write(b []byte) (int, error) {
	b[0] = 0
	return 0, nil
}

func (T3) Write(b []byte) string {
	b[0] = 0
	return ""
}

func (T4) Write(b []byte, r byte) (int, error) {
	b[0] = r
	return 0, nil
}

func (T7) Write(b Bytes) (int, error) {
	b[0] = 0
	return 0, nil
}

func (T5) Write(b []AliasByte) (int, error) {
	b[0] = 0
	return 0, nil
}

func (T6) Write(b AliasByteSlice) (AliasInt, AliasError) {
	b[0] = 0
	return 0, nil
}

func (T8) Write(b []byte) (int, error) {
	copied := append([]byte(nil), b...)
	copied[0] = 0
	_ = b[0]
	return len(copied), nil
}

func (*T9) Write(b []byte) (int, error) {
	b[1]++
	return 0, nil
}

func Write(b []byte) (int, error) {
	b[0] = 0
	return 0, nil
}

func (T1) Writer(b []byte) (int, error) {
	b[0] = 0
	return 0, nil
}

func (T2) Read(b []byte) (int, error) {
	b[0] = 0
	return 0, nil
}
`
	result := runOnePedanticRule(t, "writer-modifies-buffer", input)
	want := []struct {
		function, text string
	}{
		{"func (T1) Write", "append(b, '\\n')"},
		{"func (T2) Write", "b[0]"},
		{"func (T5) Write", "b[0]"},
		{"func (T6) Write", "b[0]"},
		{"func (*T9) Write", "b[1]"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("writer-modifies-buffer result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		body := strings.Index(input, want[index].function)
		start := body + strings.Index(input[body:], want[index].text)
		if diagnostic.RuleID != "writer-modifies-buffer" ||
			diagnostic.Message !=
				"io.Writer.Write must not modify the provided buffer, not even temporarily" ||
			diagnostic.Help !=
				"copy the data into a buffer the writer owns before changing it" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("writer-modifies-buffer diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestTimerResetResultReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func fn1() {
	t := time.NewTimer(time.Second)
	t.Reset(time.Second)
}

func fn2() {
	t := time.NewTimer(time.Second)
	_ = t.Reset(time.Second)
}

func fn3() {
	t := time.NewTimer(time.Second)
	println(t.Reset(time.Second))
}

func fn4() {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) {
		println("x")
	}
}

func fn5() {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) {
		<-t.C
	}
}

func fn6(x bool) {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) || x {
		<-t.C
	}
}

func fn7(x bool) {
	t := time.NewTimer(time.Second)
	y := t.Reset(2 * time.Second)
	z := x || y
	println(z)
	if z {
		<-t.C
	}
}

func fn8() {
	t := time.NewTimer(time.Second)
	abc := t.Reset(time.Second)
	if abc {
		<-t.C
	}
}

func fn9() {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) {
		println("x")
	}
	<-t.C
}

func fn10() {
	t := time.NewTimer(time.Second)
	if !t.Reset(time.Second) {
		<-t.C
	}
}

func fn11(ch chan int) {
	t := time.NewTimer(time.Second)
	if !t.Reset(time.Second) {
		<-ch
	}
}

func fn12(ticker *time.Ticker) {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) {
		println("x")
	} else {
		for range 2 {
			if true {
				<-t.C
			}
		}
	}
	ticker.Reset(time.Second)
}

func fn14(x bool) {
	t := time.NewTimer(time.Second)
	if t.Reset(time.Second) && x {
		<-t.C
	}
}

type fake struct{}

func (fake) Reset(time.Duration) bool { return true }

func fn13(f fake, t *time.Timer) {
	if f.Reset(time.Second) {
		<-t.C
	}
}
`
	result := runOnePedanticRule(t, "timer-reset-result", input)
	functions := []string{"func fn5", "func fn8", "func fn10", "func fn12", "func fn14"}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(functions) {
		t.Fatalf("timer-reset-result result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		body := strings.Index(input, functions[index])
		start := body + strings.Index(input[body:], "t.Reset(time.Second)")
		if diagnostic.RuleID != "timer-reset-result" ||
			diagnostic.Message !=
				"it is not possible to use Reset's return value correctly, as there is a race condition between draining the channel and the new timer expiring" ||
			diagnostic.Help !=
				"call Reset and ignore its result; since Go 1.23 the channel never delivers a stale value after Reset" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len("t.Reset(time.Second)") {
			t.Fatalf("timer-reset-result diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMisusedAPIRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range misusedAPIRuleIDs {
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
		requirement := rules.RequireSSA
		var interests []rules.NodeKind
		if ruleID == "invalid-utf8-cutset" {
			requirement = rules.RequireTypes
			interests = []rules.NodeKind{rules.NodeCallExpr}
		}
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != requirement ||
			len(metadata.NodeInterests) != len(interests) ||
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

func TestMisusedAPIRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/misused\n\ngo 1.25.0\n")
	body := `
import (
	"strings"
	"time"
)

type writer struct{}

func (writer) Write(b []byte) (int, error) {
	b[0] = 0
	return 0, nil
}

func calls(t *time.Timer) {
	_ = strings.Trim("x", "\xff")
	if !t.Reset(time.Second) {
		<-t.C
	}
}
`
	suppressed := strings.
		NewReplacer(
			"\n\tb[0] = 0",
			"\n\t//glippy:ignore writer-modifies-buffer -- fixture\n\tb[0] = 0",
			"\n\t_ = strings.Trim",
			"\n\t//glippy:ignore invalid-utf8-cutset -- fixture\n\t_ = strings.Trim",
			"\n\tif !t.Reset",
			"\n\t//glippy:ignore timer-reset-result -- fixture\n\tif !t.Reset",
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
				"func calls(t *time.Timer) {",
				"func calls(t *time.Timer) {\n\tvar broken string = 1\n\t_ = broken",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(misusedAPIRuleIDs))
	for _, ruleID := range misusedAPIRuleIDs {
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
		t.Fatalf("misused API policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != len(misusedAPIRuleIDs) {
				t.Fatalf("suppressed misused API result = %#v", file)
			}
			for _, suppression := range file.Suppressed {
				if suppression.Diagnostic.Severity != rules.SeverityError {
					t.Fatalf(
						"suppressed misused API severity = %#v",
						suppression,
					)
				}
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded misused API result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestMisusedAPIRulesRejectIncompleteInput(t *testing.T) {
	t.Parallel()

	typesRule := rules.NewInvalidUTF8CutsetRule().(rules.TypesRule)
	if findings, err := typesRule.RunTypes(nil, &ast.CallExpr{});
		err == nil || findings != nil {
		t.Fatalf("invalid-utf8-cutset RunTypes(nil, call) = %#v, %v", findings, err)
	}
	for _, rule := range
		[]rules.SSARule{
			rules.NewWriterModifiesBufferRule().(rules.SSARule),
			rules.NewTimerResetResultRule().(rules.SSARule),
		} {
		if findings, err := rule.RunSSA(nil); err == nil || findings != nil {
			t.Fatalf("%T RunSSA(nil) = %#v, %v", rule, findings, err)
		}
	}
}

func BenchmarkMisusedAPIRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(b, filepath.Join(root, "go.mod"), "module example.com/misused\n\ngo 1.25.0\n")
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"strings\"\n\nfunc trim(s string) string { return strings.Trim(s, \"\\xff\") }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(misusedAPIRuleIDs))
	for _, ruleID := range misusedAPIRuleIDs {
		overrides[ruleID] = rules.SeverityWarn
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: overrides,
		SourceGoVersion: "go1.25",
	}
	load := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
	}
	b.ReportAllocs()
	for b.Loop() {
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			load,
		)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}

func TestInvalidUTF8CutsetAndExactSuffixCutsetEachReportTheirMistake(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/overlap\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"strings\"\n\nfunc trim(v string) string {\n\tif strings.HasSuffix(v, \"\\xff\") {\n\t\tv = strings.TrimRight(v, \"\\xff\")\n\t}\n\treturn v\n}\n",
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
				"invalid-utf8-cutset": rules.SeverityWarn,
				"exact-suffix-as-cutset": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.Files) != 1 {
		t.Fatalf("overlap result = %#v, %v", result, err)
	}
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.RuleID)
	}
	if !reflect.DeepEqual(got, []string{"exact-suffix-as-cutset", "invalid-utf8-cutset"}) {
		t.Fatalf("overlap diagnostics = %#v", result.Files[0].Diagnostics)
	}
}
