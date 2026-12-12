package rulecatalog_test

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// printOfSprintfStaticcheckFixture adapts the testdata of Staticcheck's
// S1038 check; every call marked report is reported by Staticcheck.
const printOfSprintfStaticcheckFixture = `package sample

import (
	"fmt"
	"log"
	"testing"
)

func fn() {
	fmt.Print(fmt.Sprintf("%d", 1))         // report
	fmt.Println(fmt.Sprintf("%d", 1))       // report
	fmt.Fprint(nil, fmt.Sprintf("%d", 1))   // report
	fmt.Fprintln(nil, fmt.Sprintf("%d", 1)) // report
	_ = fmt.Sprint(fmt.Sprintf("%d", 1))    // report
	_ = fmt.Sprintln(fmt.Sprintf("%d", 1))  // report

	arg := "%d"
	fmt.Println(fmt.Sprintf(arg, 1))
}

func Sprintf(string) string { return "" }

type Embedding1 struct {
	*testing.T
}

type Embedding2 struct {
	*testing.T
}

func (e Embedding2) Errorf() {}

type Embedding3 struct {
	*testing.T
}

func (e Embedding3) Error(string, ...interface{}) {}

type Embedding4 struct {
	testing.TB
}

func fn2() {
	var t *testing.T
	var b *testing.B
	var tb testing.TB

	t.Error(fmt.Sprintf(""))  // report
	b.Error(fmt.Sprintf(""))  // report
	tb.Error(fmt.Sprintf("")) // report
	t.Fatal(fmt.Sprintf(""))  // report
	b.Fatal(fmt.Sprintf(""))  // report
	tb.Fatal(fmt.Sprintf("")) // report
	t.Log(fmt.Sprintf(""))    // report
	b.Log(fmt.Sprintf(""))    // report
	tb.Log(fmt.Sprintf(""))   // report
	t.Skip(fmt.Sprintf(""))   // report
	b.Skip(fmt.Sprintf(""))   // report
	tb.Skip(fmt.Sprintf(""))  // report

	var e1 Embedding1
	var e2 Embedding2
	var e3 Embedding3
	var e4 Embedding4
	e1.Error(fmt.Sprintf("")) // report
	e1.Fatal(fmt.Sprintf("")) // report
	e2.Error(fmt.Sprintf(""))
	e2.Fatal(fmt.Sprintf("")) // report
	e3.Error(fmt.Sprintf(""))
	e3.Fatal(fmt.Sprintf("")) // report
	e4.Error(fmt.Sprintf("")) // report
	e4.Fatal(fmt.Sprintf("")) // report

	log.Fatal(fmt.Sprintf(""))   // report
	log.Fatalln(fmt.Sprintf("")) // report
	log.Panic(fmt.Sprintf(""))   // report
	log.Panicln(fmt.Sprintf("")) // report
	log.Print(fmt.Sprintf(""))   // report
	log.Println(fmt.Sprintf("")) // report

	var l *log.Logger
	l.Fatal(fmt.Sprintf(""))   // report
	l.Fatalln(fmt.Sprintf("")) // report
	l.Panic(fmt.Sprintf(""))   // report
	l.Panicln(fmt.Sprintf("")) // report
	l.Print(fmt.Sprintf(""))   // report
	l.Println(fmt.Sprintf("")) // report
}
`

func TestPrintOfSprintfMatchesStaticcheckS1038(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "print-of-sprintf", printOfSprintfStaticcheckFixture)
	reportedLines := make(map[int]bool)
	for _, diagnostic := range result.Files[0].Diagnostics {
		line := strings.Count(
			printOfSprintfStaticcheckFixture[:diagnostic.Range.Start],
			"\n",
		)
		reportedLines[line] = true
	}
	lines := strings.Split(printOfSprintfStaticcheckFixture, "\n")
	for index, line := range lines {
		if strings.HasSuffix(line, "// report") != reportedLines[index] {
			t.Errorf("line %d %q reported = %v", index + 1, line, reportedLines[index])
		}
	}
	if len(result.Files[0].Diagnostics) != len(reportedLines) {
		t.Fatalf("print-of-sprintf reported one line twice: %#v", result)
	}
}

func TestPrintOfSprintfReportsAndFixesEachVariant(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"io"
	"log"
	"testing"
)

func run(w io.Writer, t *testing.T, tb testing.TB, l *log.Logger, n int, s string, err error) {
	fmt.Print(fmt.Sprintf("a %d", n))
	fmt.Println(fmt.Sprintf("b %d", n))
	fmt.Fprint(w, fmt.Sprintf("c %s", s))
	fmt.Fprintln(w, fmt.Sprintf("d %s", s))
	_ = fmt.Sprint(fmt.Sprintf("e %d", n))
	_ = fmt.Sprintln(fmt.Sprintf("f %d", n))
	log.Print(fmt.Sprintf("g %s", s))
	log.Println(fmt.Sprintf("h %d", n))
	log.Println(fmt.Sprintf("i %s", s))
	log.Panic(fmt.Sprintf("j %s", s))
	log.Panicln(fmt.Sprintf("k %d.", n))
	l.Print(fmt.Sprintf("l %s", s))
	l.Println(fmt.Sprintf("m %s.", s))
	l.Fatalln(fmt.Sprintf("n %v", s))
	l.Panicln(fmt.Sprintf("o %d", n))
	t.Error(fmt.Sprintf("got %d, want %d", n, n))
	t.Log(fmt.Sprintf("p %v", s))
	t.Log(fmt.Sprintf("q %q", s))
	tb.Fatal(fmt.Sprintf("r %c", n))
	tb.Skip(fmt.Sprintf("s %T", s))
	t.Log(fmt.Sprintf("t %d %d", n))
	t.Log(fmt.Sprintf("u\n"))
	t.Log(fmt.Sprintf(""))
	t.Log(fmt.Sprintf("v %v", err))
}
`
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	want := []struct {
		call string
		name string
		fixed string
	}{
		{`fmt.Print(fmt.Sprintf("a %d", n))`, "fmt.Printf", `fmt.Printf("a %d", n)`},
		{`fmt.Println(fmt.Sprintf("b %d", n))`, "fmt.Printf", `fmt.Printf("b %d\n", n)`},
		{
			`fmt.Fprint(w, fmt.Sprintf("c %s", s))`,
			"fmt.Fprintf",
			`fmt.Fprintf(w, "c %s", s)`,
		},
		{
			`fmt.Fprintln(w, fmt.Sprintf("d %s", s))`,
			"fmt.Fprintf",
			`fmt.Fprintf(w, "d %s\n", s)`,
		},
		{`fmt.Sprint(fmt.Sprintf("e %d", n))`, "fmt.Sprintf", `fmt.Sprintf("e %d", n)`},
		{`fmt.Sprintln(fmt.Sprintf("f %d", n))`, "fmt.Sprintf", `fmt.Sprintf("f %d\n", n)`},
		{`log.Print(fmt.Sprintf("g %s", s))`, "log.Printf", `log.Printf("g %s", s)`},
		{`log.Println(fmt.Sprintf("h %d", n))`, "log.Printf", `log.Printf("h %d", n)`},
		{`log.Println(fmt.Sprintf("i %s", s))`, "log.Printf", `log.Printf("i %s\n", s)`},
		{`log.Panic(fmt.Sprintf("j %s", s))`, "log.Panicf", `log.Panicf("j %s", s)`},
		{`log.Panicln(fmt.Sprintf("k %d.", n))`, "log.Panicf", `log.Panicf("k %d.\n", n)`},
		{`l.Print(fmt.Sprintf("l %s", s))`, "l.Printf", `l.Printf("l %s", s)`},
		{`l.Println(fmt.Sprintf("m %s.", s))`, "l.Printf", `l.Printf("m %s.", s)`},
		{`l.Fatalln(fmt.Sprintf("n %v", s))`, "l.Fatalf", `l.Fatalf("n %v\n", s)`},
		{`l.Panicln(fmt.Sprintf("o %d", n))`, "l.Panicf", `l.Panicf("o %d\n", n)`},
		{
			`t.Error(fmt.Sprintf("got %d, want %d", n, n))`,
			"t.Errorf",
			`t.Errorf("got %d, want %d", n, n)`,
		},
		{`t.Log(fmt.Sprintf("p %v", s))`, "t.Logf", `t.Logf("p %v\n", s)`},
		{`t.Log(fmt.Sprintf("q %q", s))`, "t.Logf", `t.Logf("q %q", s)`},
		{`tb.Fatal(fmt.Sprintf("r %c", n))`, "tb.Fatalf", `tb.Fatalf("r %c\n", n)`},
		{`tb.Skip(fmt.Sprintf("s %T", s))`, "tb.Skipf", `tb.Skipf("s %T", s)`},
		{`t.Log(fmt.Sprintf("t %d %d", n))`, "t.Logf", `t.Logf("t %d %d", n)`},
		{`t.Log(fmt.Sprintf("u\n"))`, "t.Logf", `t.Logf("u\n\n")`},
		{`t.Log(fmt.Sprintf(""))`, "t.Logf", `t.Logf("")`},
		{`t.Log(fmt.Sprintf("v %v", err))`, "t.Logf", `t.Logf("v %v\n", err)`},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("print-of-sprintf result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		expected := want[index]
		start := strings.Index(input, expected.call)
		if diagnostic.RuleID != "print-of-sprintf" ||
			diagnostic.MessageKey != "print-of-sprintf" ||
			diagnostic.Message !=
				"use " +
					expected.name +
					" instead of formatting the text with fmt.Sprintf first" ||
			diagnostic.Help !=
				"pass the format and its arguments to " + expected.name ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.call) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-format-variant" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe {
			t.Fatalf("print-of-sprintf diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	applied := applyAllSafeFixes(t, result)
	for _, expected := range want {
		if !strings.Contains(applied, expected.fixed + "\n") {
			t.Errorf("fixed source lacks %s:\n%s", expected.fixed, applied)
		}
	}
	second := runOnePedanticRule(t, "print-of-sprintf", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed print-of-sprintf result = %#v", second)
	}
}

func TestPrintOfSprintfReportsWithoutFixWhenOutputCouldChange(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport (\n\t\"fmt\"\n\t\"log\"\n\t\"testing\"\n)\n\n" +
		"const constant = \"constant %v\"\n\n" +
		"func run(t *testing.T, n int, s string, format string, values []any) {\n" +
		"\tfmt.Println(fmt.Sprintf(`raw %d`, n))\n" +
		"\tfmt.Println(fmt.Sprintf(\"spread %d\", values...))\n" +
		"\tfmt.Println(fmt.Sprintf(\"extra %d\", n, n))\n" +
		"\tfmt.Println(fmt.Sprintf(\"index %[1]d\", n))\n" +
		"\tfmt.Println(fmt.Sprintf(\"dangling %\", n))\n" +
		"\tfmt.Println(fmt.Sprintf(\"dot %5.\", n))\n" +
		"\tlog.Println(fmt.Sprintf(format, n))\n" +
		"\tlog.Println(fmt.Sprintf(constant, s))\n" +
		"\tt.Log(fmt.Sprintf(\"spread %s\", values...))\n" +
		"\tt.Log(fmt.Sprintf(`raw %v`, s))\n" +
		"}\n"
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 10 {
		t.Fatalf("print-of-sprintf unfixable result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) != 0 || len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf(
				"print-of-sprintf unfixable diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestPrintOfSprintfFixesDotImportedFunctions(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport (\n\t\"fmt\"\n\t. \"fmt\"\n)\n\n" +
		"func run(n int) {\n" +
		"\tPrint(fmt.Sprintf(\"dot import %d\", n))\n" +
		"\tPrint(Sprintf(\"both %d\", n))\n" +
		"}\n"
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	if diagnostics := result.Files[0].Diagnostics;
		len(diagnostics) != 2 ||
			diagnostics[0].Message !=
				"use Printf instead of formatting the text with fmt.Sprintf first" {
		t.Fatalf("print-of-sprintf dot import result = %#v", result)
	}
	applied := applyAllSafeFixes(t, result)
	// The qualified import is left unused and goes; the dot import stays.
	want := "package sample\n\nimport (\n\t. \"fmt\"\n)\n\n" +
		"func run(n int) {\n" +
		"\tPrintf(\"dot import %d\", n)\n" +
		"\tPrintf(\"both %d\", n)\n" +
		"}\n"
	if applied != want {
		t.Fatalf("print-of-sprintf fixed source = %q", applied)
	}
	// The fixed source loads, so it compiles, and reports nothing more.
	if second := runOnePedanticRule(t, "print-of-sprintf", applied);
		len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed print-of-sprintf result = %#v", second)
	}
}

func TestPrintOfSprintfReportsShadowedDotImportWithoutFix(t *testing.T) {
	t.Parallel()

	// A local Printf hides fmt.Printf at the call, so no rename is safe.
	input := "package sample\n\nimport . \"fmt\"\n\n" +
		"func run(n int) {\n" +
		"\tPrintf := func(format string, arguments ...any) {}\n" +
		"\t_ = Printf\n" +
		"\tPrint(Sprintf(\"shadowed %d\", n))\n}\n"
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	if diagnostics := result.Files[0].Diagnostics;
		len(diagnostics) != 1 ||
			len(diagnostics[0].Fixes) != 0 ||
			len(diagnostics[0].WithheldFixes) != 0 {
		t.Fatalf("print-of-sprintf shadowed dot import result = %#v", result)
	}
}

func TestPrintOfSprintfIgnoresOtherCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"log"
	"os"
	"testing"
)

type printer struct{}

func (printer) Print(values ...any) {}

func (printer) Printf(format string, values ...any) {}

type logger struct{ *log.Logger }

func (logger) Printf(format string, values ...any) {}

type sink struct {
	Log func(values ...any)
}

func run(t *testing.T, p printer, l logger, s sink, n int, format string) {
	fmt.Println(fmt.Sprintf(format, n))
	fmt.Println(fmt.Sprintf("a %d", n), n)
	fmt.Print(fmt.Sprint(n))
	fmt.Print("text", fmt.Sprintf("%d", n))
	fmt.Fprint(os.Stdout)
	fmt.Printf(fmt.Sprintf("%d", n))
	fmt.Println()
	p.Print(fmt.Sprintf("%d", n))
	l.Print(fmt.Sprintf("%d", n))
	s.Log(fmt.Sprintf("%d", n))
	t.Logf(fmt.Sprintf("%d", n))
	t.Helper()
	(*testing.T).Log(t, fmt.Sprintf("%d", n))
	_ = os.Getenv(fmt.Sprintf("%d", n))
}
`
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("print-of-sprintf negative result = %#v", result)
	}
}

func TestPrintOfSprintfWithholdsFixesThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"testing"
)

func run(t *testing.T, n int) {
	t.Log(( /* paren open */ fmt.Sprintf("a %d", n)))
	t.Log(fmt.Sprintf("b %d", n) /* after */)
	t.Log(fmt. /* inside */ Sprintf("c %d", n))
	t.Log((fmt.Sprintf("d %d", n) /* paren */))
}
`
	result := runOnePedanticRule(t, "print-of-sprintf", input)
	if len(result.Files[0].Diagnostics) != 4 {
		t.Fatalf("print-of-sprintf comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "use-format-variant" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"removing the fmt.Sprintf call would remove comments" {
			t.Fatalf("print-of-sprintf comment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPrintOfSprintfFixKeepsCommentsAndLayoutInsideTheArguments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"os"
	"testing"
)

func run(t *testing.T, n int) {
	fmt.Fprintln(
		os.Stdout, // destination
		fmt.Sprintf(
			"multi %d", // the count
			n,
		),
	)
	t.Log((fmt.Sprintf("paren %d", n)))
	(t.Log)(fmt.Sprintf(("inner %d"), n))
	t.Log( /* before */ fmt.Sprintf("before %d", n))
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "print-of-sprintf", input))
	want := `package sample

import (
	"fmt"
	"os"
	"testing"
)

func run(t *testing.T, n int) {
	fmt.Fprintf(
		os.Stdout, // destination
		"multi %d\n", // the count
		n,
	)
	t.Logf("paren %d", n)
	(t.Logf)(("inner %d"), n)
	t.Logf(
		/* before */
		"before %d",
		n,
	)
}
`
	if applied != want {
		t.Fatalf("print-of-sprintf fixed source = %q", applied)
	}
}

// TestPrintOfSprintfFixKeepsFormattedText checks every fix the rule offers
// for a set of awkward formats against the fmt package: the text the fixed
// call produces must equal the text of the original call, with values chosen
// to end in a newline wherever a value can.
func TestPrintOfSprintfFixKeepsFormattedText(t *testing.T) {
	t.Parallel()

	formats := []string{
		"",
		"plain",
		"plain\n",
		"a %d",
		"a %d\n",
		"%c",
		"%q",
		"%x",
		"%X",
		"%v",
		"%s",
		"%d.",
		"%5.",
		"%",
		"%-",
		"%[1]d",
		"%*d",
		"%.*d",
		"%d %d",
		"%%",
		"100%%\n",
		"%-4d",
		"%.2f",
		"%T",
		"%U",
		"%t",
		"%#q",
		"%+v",
		"% x",
		"%w",
		"%!",
		"é %d",
		"%99999999d",
		"%.99999999d",
		"%1000000d",
	}
	type call struct {
		format string
		argument string
		sink string
	}
	calls := make([]call, 0)
	var source strings.Builder
	source.WriteString(
		"package sample\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\n" +
			"func run(t *testing.T, n int, s string) {\n",
	)
	for _, format := range formats {
		for _, argument := range []string{"n", "s"} {
			for _, sink := range []string{"fmt.Println", "t.Log"} {
				calls = append(
					calls,
					call{format: format, argument: argument, sink: sink},
				)
				fmt.Fprintf(
					&source,
					"\t%s(fmt.Sprintf(%s, %s))\n",
					sink,
					strconv.Quote(format),
					argument,
				)
			}
		}
	}
	source.WriteString("}\n")
	result := runOnePedanticRule(t, "print-of-sprintf", source.String())
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(calls) {
		t.Fatalf("print-of-sprintf property result has %d diagnostics", len(diagnostics))
	}
	values := map[string]any{"n": 10, "s": "line\n"}
	fixed := 0
	for index, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) == 0 {
			continue
		}
		fixed++
		current := calls[index]
		format := current.format
		for _, edit := range diagnostic.Fixes[0].Edits {
			if edit.NewText == `\n"` {
				format += "\n"
			}
		}
		value := values[current.argument]
		original := fmt.Sprintf(current.format, value) + "\n"
		replacement := fmt.Sprintf(format, value)
		if current.sink == "t.Log" {
			original = strings.TrimSuffix(original, "\n")
			replacement = strings.TrimSuffix(replacement, "\n")
		}
		if original != replacement {
			t.Errorf(
				"%s(fmt.Sprintf(%q, %s)) fixed with format %q: %q != %q",
				current.sink,
				current.format,
				current.argument,
				format,
				original,
				replacement,
			)
		}
	}
	if fixed < len(calls) / 2 {
		t.Fatalf("print-of-sprintf fixed only %d of %d calls", fixed, len(calls))
	}
}

func TestPrintOfSprintfKeepsExistingFormattingRulesFindings(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

func run(name string) error {
	fmt.Print(fmt.Sprintf("%s", name))
	fmt.Println(fmt.Sprintf("ready"))
	fmt.Print(fmt.Sprintf("%d", name))
	return errors.New(fmt.Sprintf("%s", name))
}
`
	root := t.TempDir()
	writeFixture(t, root + "/go.mod", "module example.com/overlap\n\ngo 1.25.0\n")
	writeFixture(t, root + "/sample.go", input)
	result := runRulesInDirectory(
		t,
		root,
		"print-of-sprintf",
		"errors-new-sprintf",
		"unnecessary-sprintf",
		"unnecessary-format",
		"printf-arguments",
	)
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
		got = append(got, fmt.Sprintf("%d:%s", line, diagnostic.RuleID))
	}
	want := []string{
		"9:print-of-sprintf",
		"9:unnecessary-sprintf",
		"10:print-of-sprintf",
		"10:unnecessary-format",
		"11:print-of-sprintf",
		"11:printf-arguments",
		"12:errors-new-sprintf",
		"12:unnecessary-sprintf",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overlapping findings = %v", got)
	}
}

func TestPrintOfSprintfMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("print-of-sprintf")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryPerformance},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-format-variant" ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S1038") {
		t.Fatalf("print-of-sprintf metadata = %#v, found = %v", metadata, found)
	}
}

func TestPrintOfSprintfRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewPrintOfSprintfRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}

func TestSprintfSimplificationRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	body := `
import (
	"errors"
	"fmt"
	"regexp"
)

func run(n int) error {
	fmt.Print(fmt.Sprintf("%d", n))
	_ = regexp.MustCompile("\\d")
	return errors.New(fmt.Sprintf("%d", n))
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sprintfpolicy\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n" +
			strings.Replace(
				strings.Replace(
					strings.Replace(
						body,
						"\tfmt.Print(",
						"\t//glippy:ignore print-of-sprintf -- mirrors a generated twin\n\tfmt.Print(",
						1,
					),
					"\t_ = regexp",
					"\t//glippy:ignore escaped-regexp-literal -- mirrors a generated twin\n\t_ = regexp",
					1,
				),
				"\treturn errors",
				"\t//glippy:ignore errors-new-sprintf -- mirrors a generated twin\n\treturn errors",
				1,
			),
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n" +
			strings.ReplaceAll(body, "func run(", "func generated("),
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n" +
			strings.Replace(
				body,
				"{\n",
				"{\n\tvar broken string = 1\n\t_ = broken\n",
				1,
			),
	)
	result := runRulesInDirectory(
		t,
		root,
		"print-of-sprintf",
		"errors-new-sprintf",
		"escaped-regexp-literal",
	)
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("sprintf simplification policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 3 {
				t.Fatalf("suppressed sprintf simplification result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded sprintf simplification result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func BenchmarkPrintOfSprintfPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"print-of-sprintf",
		"package sample\nimport \"fmt\"\nfunc run(n int) { fmt.Println(fmt.Sprintf(\"%d\", n)) }\n",
	)
}

func TestPrintOfSprintfFixesDotImportedLog(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport (\n\t\"fmt\"\n\t. \"log\"\n)\n\n" +
		"func run(s string) {\n\tPrint(fmt.Sprintf(\"g %s\", s))\n}\n"
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "print-of-sprintf", input))
	want := "package sample\n\nimport (\n\t. \"log\"\n)\n\n" +
		"func run(s string) {\n\tPrintf(\"g %s\", s)\n}\n"
	if applied != want {
		t.Fatalf("print-of-sprintf fixed source = %q", applied)
	}
	if second := runOnePedanticRule(t, "print-of-sprintf", applied);
		len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed print-of-sprintf result = %#v", second)
	}
}
