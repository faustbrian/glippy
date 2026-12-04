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

var constantArgumentRuleIDs = []string{
	"invalid-template",
	"invalid-time-parse-layout",
	"exec-command-shell-string",
	"invalid-url",
	"swapped-seek-arguments",
	"invalid-listen-address",
}

type constantArgumentExpectation struct {
	text string
	message string
	help string
}

func assertConstantArgumentDiagnostics(
	t *testing.T,
	ruleID string,
	input string,
	want []constantArgumentExpectation,
) analysis.PackageResult {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, input)
	texts := make([]string, 0, len(want))
	for _, expectation := range want {
		texts = append(texts, expectation.text)
	}
	assertRuleRanges(t, input, result, ruleID, ruleID, texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
	}
	return result
}

func TestInvalidTemplateReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	th "html/template"
	tt "text/template"
)

type parser struct{}

func (parser) Parse(string) {}

type pointerParser struct{}

func (*pointerParser) Parse(string) {}

type Template struct{}

func (*Template) Parse(string) {}

func New(string) *Template { return nil }

func newParser() parser { return parser{} }

func newPointer() *pointerParser { return nil }

func fn(dynamic string) {
	tt.New("").Parse(tmpl1)
	tt.New("").Parse(tmpl2)
	t1 := tt.New("")
	t1.Parse(bad)
	th.New("").Parse(tmpl1)
	th.New("").Parse(tmpl2)
	t2 := th.New("")
	t2.Parse(bad)
	tt.New("").Delims("[[", "]]").Parse("{{abc-}}")
	tt.New("").Parse("{{if}}")
	tt.New("").Parse("{{.Name}}")
	tt.New("").Parse(dynamic)
	tt.Must(tt.New("").Parse(tmpl1))
	tt.New("").Funcs(nil).Parse(bad)
	_ = tt.New("").Parse
	newParser().Parse(bad)
	newPointer().Parse(bad)
	New("").Parse(bad)
}

const tmpl1 = ` +
		"`{{.Name}} {{.LastName}`" +
		`
const tmpl2 = ` +
		"`{{fn}}`" +
		`
const bad = tmpl1
`
	message := "template: :1: bad character U+007D '}'"
	assertConstantArgumentDiagnostics(
		t,
		"invalid-template",
		input,
		[]constantArgumentExpectation{
			{"tmpl1", message, "fix the template syntax"},
			{"tmpl1", message, "fix the template syntax"},
			{"tmpl1", message, "fix the template syntax"},
		},
	)
}

func TestInvalidTimeParseLayoutReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func fn(dynamic string) {
	time.Parse("12345", "")
	time.Parse(c1, "")
	time.Parse(c2, "")
	time.Parse(time.RFC3339Nano, "")
	time.Parse(time.Kitchen, "")
	time.Parse("2006-01-02 13:04", "")
	time.Parse("YYYY-MM-DD", "")
	time.Parse("2006-01-02_15:04:05Z07:00", "")
	time.Parse(dynamic, "")
	time.ParseInLocation("12345", "", time.UTC)
}

const c1 = "12345"
const c2 = "2006"
`
	help := "write the layout in Go's reference time, Mon Jan 2 15:04:05 MST 2006"
	assertConstantArgumentDiagnostics(
		t,
		"invalid-time-parse-layout",
		input,
		[]constantArgumentExpectation{
			{
				`"12345"`,
				`parsing time "12345" as "12345": cannot parse "" as "4"`,
				help,
			},
			{"c1", `parsing time "12345" as "12345": cannot parse "" as "4"`, help},
			{
				`"2006-01-02 13:04"`,
				`parsing time "2006-01-02 13:04": month out of range`,
				help,
			},
		},
	)
}

func TestExecCommandShellStringReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"os/exec"
)

func fn(ctx context.Context, dynamic string) {
	exec.Command("ls")
	exec.Command("ls arg1")
	exec.Command(` +
		"`C:\\Program Files\\this\\is\\insane.exe`" +
		`)
	exec.Command("/Library/Application Support/VMware Tools/vmware-tools-daemon")
	exec.CommandContext(ctx, "git status")
	exec.CommandContext(ctx, "git")
	exec.Command(dynamic)
	exec.LookPath("ls arg1")
}
`
	help := "pass the program name alone and each argument separately"
	assertConstantArgumentDiagnostics(
		t,
		"exec-command-shell-string",
		input,
		[]constantArgumentExpectation{
			{
				`"ls arg1"`,
				"exec.Command program name looks like a shell command, but a program name or path is expected",
				help,
			},
			{
				`"git status"`,
				"exec.CommandContext program name looks like a shell command, but a program name or path is expected",
				help,
			},
		},
	)
}

func TestInvalidURLReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/url"

func fn(dynamic string) {
	url.Parse("foobar")
	url.Parse(":")
	url.Parse("https://golang.org")
	url.Parse("http://[::1")
	url.Parse(dynamic)
	url.ParseRequestURI(":")
}
`
	assertConstantArgumentDiagnostics(
		t,
		"invalid-url",
		input,
		[]constantArgumentExpectation{
			{
				`":"`,
				`":" is not a valid URL: parse ":": missing protocol scheme`,
				"fix the URL",
			},
			{
				`"http://[::1"`,
				`"http://[::1" is not a valid URL: parse "http://[::1": missing ']' in host`,
				"fix the URL",
			},
		},
	)
}

func TestSwappedSeekArgumentsReportsStaticcheckPositivesWithSuggestion(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"math"
	myio "io"
	"os"
)

type T struct{}

func (T) Seek(whence int, offset int64) (int64, error) {
	return 0, nil
}

func fn(s io.Seeker, f *os.File, t T) {
	const SeekStart = 0
	s.Seek(0, 0)
	s.Seek(0, io.SeekStart)
	s.Seek(io.SeekStart, 0)
	s.Seek(myio.SeekStart, 0)
	s.Seek(SeekStart, 0)
	f.Seek(io.SeekEnd, -4)
	t.Seek(io.SeekStart, 0)
	_ = io.SeekCurrent
	offsets := struct{ start int64 }{}
	s.Seek(offsets.start, 0)
	s.Seek(math.MaxInt8, 0)
	seek := f.Seek
	seek(io.SeekCurrent, 0)
}
`
	result := assertConstantArgumentDiagnostics(
		t,
		"swapped-seek-arguments",
		input,
		[]constantArgumentExpectation{
			{
				"s.Seek(io.SeekStart, 0)",
				"the first argument of Seek is the offset, but io.SeekStart is passed instead",
				"pass the offset first and the whence value second",
			},
			{
				"s.Seek(myio.SeekStart, 0)",
				"the first argument of Seek is the offset, but io.SeekStart is passed instead",
				"pass the offset first and the whence value second",
			},
			{
				"f.Seek(io.SeekEnd, -4)",
				"the first argument of Seek is the offset, but io.SeekEnd is passed instead",
				"pass the offset first and the whence value second",
			},
		},
	)
	swapped := []struct {
		first, second string
	}{{"io.SeekStart", "0"}, {"myio.SeekStart", "0"}, {"io.SeekEnd", "-4"}}
	for index, diagnostic := range result.Files[0].Diagnostics {
		fixes := diagnostic.Fixes
		if len(fixes) != 1 ||
			fixes[0].Name != "swap-seek-arguments" ||
			fixes[0].Safety != rules.FixSuggestion ||
			len(fixes[0].Edits) != 2 ||
			input[fixes[0].Edits[0].Range.Start:fixes[0].Edits[0].Range.End] !=
				swapped[index].first ||
			fixes[0].Edits[0].NewText != swapped[index].second ||
			input[fixes[0].Edits[1].Range.Start:fixes[0].Edits[1].Range.End] !=
				swapped[index].second ||
			fixes[0].Edits[1].NewText != swapped[index].first {
			t.Fatalf("swapped-seek-arguments fix[%d] = %#v", index, fixes)
		}
	}
}

func TestInvalidListenAddressReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func fn(dynamic string) {
	http.ListenAndServe("localhost:8080/", nil)
	http.ListenAndServe("localhost", nil)
	http.ListenAndServe("localhost:8080", nil)
	http.ListenAndServe(":8080", nil)
	http.ListenAndServe(":http", nil)
	http.ListenAndServe("localhost:http", nil)
	http.ListenAndServe("local_host:8080", nil)
	http.ListenAndServe("", nil)
	http.ListenAndServe(":http-alt", nil)
	http.ListenAndServeTLS(":70000", "cert", "key", nil)
	http.ListenAndServe(":-http", nil)
	http.ListenAndServe(":http-", nil)
	http.ListenAndServe(":ht--tp", nil)
	http.ListenAndServe(":", nil)
	http.ListenAndServe("localhost:", nil)
	http.ListenAndServe(":abcdefghijklmnop", nil)
	http.ListenAndServe(":12a_", nil)
	http.ListenAndServe(":123-4", nil)
	http.ListenAndServe(dynamic, nil)
}
`
	message := "invalid port or service name in host:port pair"
	help := "write the address as host:port, such as localhost:8080 or :http"
	assertConstantArgumentDiagnostics(
		t,
		"invalid-listen-address",
		input,
		[]constantArgumentExpectation{
			{`"localhost:8080/"`, message, help},
			{`"localhost"`, message, help},
			{`":70000"`, message, help},
			{`":-http"`, message, help},
			{`":http-"`, message, help},
			{`":ht--tp"`, message, help},
			{`":abcdefghijklmnop"`, message, help},
			{`":12a_"`, message, help},
			{`":123-4"`, message, help},
		},
	)
}

func TestConstantArgumentRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/constants\n\ngo 1.25.0\n",
	)
	body := `
import (
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"text/template"
	"time"
)

func calls(f *os.File) {
	template.New("").Parse("{{.Name}")
	time.Parse("12345", "")
	exec.Command("ls -la")
	url.Parse(":")
	f.Seek(io.SeekStart, 0)
	http.ListenAndServe("localhost", nil)
}
`
	suppressed := "package sample\n" +
		strings.ReplaceAll(
			body,
			"\n\ttemplate.New",
			"\n\t//glippy:ignore invalid-template -- fixture\n\ttemplate.New",
		)
	suppressed = strings.
		NewReplacer(
			"\n\ttime.Parse",
			"\n\t//glippy:ignore invalid-time-parse-layout -- fixture\n\ttime.Parse",
			"\n\texec.Command",
			"\n\t//glippy:ignore exec-command-shell-string -- fixture\n\texec.Command",
			"\n\turl.Parse",
			"\n\t//glippy:ignore invalid-url -- fixture\n\turl.Parse",
			"\n\tf.Seek",
			"\n\t//glippy:ignore swapped-seek-arguments -- fixture\n\tf.Seek",
			"\n\thttp.Listen",
			"\n\t//glippy:ignore invalid-listen-address -- fixture\n\thttp.Listen",
		).
		Replace(suppressed)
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
				"func calls(f *os.File) {",
				"func calls(f *os.File) {\n\tvar broken string = 1\n\t_ = broken",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(constantArgumentRuleIDs))
	for _, ruleID := range constantArgumentRuleIDs {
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
		t.Fatalf("constant argument policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != len(constantArgumentRuleIDs) {
				t.Fatalf("suppressed constant argument result = %#v", file)
			}
			for index, suppression := range file.Suppressed {
				if suppression.Diagnostic.RuleID !=
					constantArgumentRuleIDs[index] ||
					suppression.Diagnostic.Severity != rules.SeverityError {
					t.Fatalf(
						"suppressed constant argument[%d] = %#v",
						index,
						suppression,
					)
				}
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded constant argument result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestConstantArgumentRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range constantArgumentRuleIDs {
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
		wantFixes := 0
		if ruleID == "swapped-seek-arguments" {
			wantFixes = 1
		}
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeCallExpr},
			) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.KnownLimitations) == 0 ||
			len(metadata.Examples) != 1 ||
			len(metadata.Fixes) != wantFixes {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestConstantArgumentRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	constructors := []func() rules.Rule{
		rules.NewInvalidTemplateRule,
		rules.NewInvalidTimeParseLayoutRule,
		rules.NewExecCommandShellStringRule,
		rules.NewInvalidURLRule,
		rules.NewSwappedSeekArgumentsRule,
		rules.NewInvalidListenAddressRule,
	}
	for _, constructor := range constructors {
		rule := constructor().(rules.TypesRule)
		if findings, err := rule.RunTypes(nil, &ast.CallExpr{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, call) = %#v, %v", rule, findings, err)
		}
	}
}

func BenchmarkConstantArgumentRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/constants\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"time\"\n\nfunc parse() { time.Parse(\"12345\", \"\") }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(constantArgumentRuleIDs))
	for _, ruleID := range constantArgumentRuleIDs {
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
