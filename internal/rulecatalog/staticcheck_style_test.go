package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/types"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var staticcheckStyleRuleIDs = []string{
	"error-not-last-result",
	"duration-unit-suffix",
	"http-status-literal",
	"invisible-character-literal",
	"default-case-position",
	"yoda-condition",
}

func TestErrorNotLastResultReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

type Alias = error

func fn1() (error, int)        { return nil, 0 }
func fn2() (a, b error, c int) { return nil, nil, 0 }
func fn3() (a int, b, c error) { return 0, nil, nil }
func fn4() (error, error)      { return nil, nil }
func fn5() int                 { return 0 }
func fn6() (int, error)        { return 0, nil }
func fn7() (error, int, error) { return nil, 0, nil }
func fn8() (error, bool)       { return nil, false }
func fn9() (int, error, bool)  { return 0, nil, false }
func fn10() (Alias, int)       { return nil, 0 }
func fn11()                    {}
func fn12() (error, int, string) { return nil, 0, "" }
func fn13() (int, string)        { return 0, "" }

var literal = func() (error, string) { return nil, "" }

type receiver struct{}

func (receiver) method() (error, int) { var zero int; return nil, zero }

func generic[T any]() (error, T) { var zero T; return nil, zero }

type iface interface {
	Method() (error, int)
}

type signature func() (error, int)
`
	result := runOnePedanticRule(t, "error-not-last-result", input)
	want := []struct {
		function, text string
	}{
		{"func fn1", "error"},
		{"func fn2", "b"},
		{"func fn10", "Alias"},
		{"func fn12", "error"},
		{"var literal", "error"},
		{"func (receiver) method", "error"},
		{"func generic", "error"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("error-not-last-result result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		anchor := strings.Index(input, want[index].function)
		start := anchor +
			strings.Index(
				input[anchor + len(want[index].function):],
				want[index].text,
			) +
			len(want[index].function)
		if diagnostic.Message != "error should be returned as the last result" ||
			diagnostic.Help != "move the error to the end of the result list" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("error-not-last-result diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestDurationUnitSuffixReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type T1 struct {
	aMS     int
	B       time.Duration
	BMillis time.Duration
}

func fn1(a, b, cMS time.Duration) (resultSecs *time.Duration) {
	var x time.Duration
	var xMS time.Duration
	var y, yMS time.Duration
	var zMS = time.Second
	aMS := time.Second
	unrelated, aMS := 0, 0
	aMS, bMS := 0, time.Second
	const delayUsec = time.Microsecond
	countMs := 3

	_, _, _, _, _, _, _, _, _ = x, xMS, y, yMS, zMS, aMS, unrelated, bMS, countMs
	return nil
}
`
	result := runOnePedanticRule(t, "duration-unit-suffix", input)
	want := []struct {
		name, typ, suffix string
	}{
		{"BMillis", "time.Duration", "Millis"},
		{"cMS", "time.Duration", "MS"},
		{"resultSecs", "*time.Duration", "Secs"},
		{"xMS", "time.Duration", "MS"},
		{"yMS", "time.Duration", "MS"},
		{"zMS", "time.Duration", "MS"},
		{"aMS", "time.Duration", "MS"},
		{"bMS", "time.Duration", "MS"},
		{"delayUsec", "time.Duration", "Usec"},
	}
	texts := make([]string, 0, len(want))
	for _, expectation := range want {
		texts = append(texts, expectation.name)
	}
	assertRuleRanges(t, input, result, "duration-unit-suffix", "duration-unit-suffix", texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		message := want[index].name +
			" is of type " +
			want[index].typ +
			"; don't use unit-specific suffix \"" +
			want[index].suffix +
			"\""
		if diagnostic.Message != message ||
			diagnostic.Help !=
				"drop the unit from the name; the time.Duration type carries it" {
			t.Fatalf("duration-unit-suffix diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestHTTPStatusLiteralReportsStaticcheckPositivesWithSafeFix(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	web "net/http"
	. "net/http"
)

func fn() {
	http.Error(nil, "", 506)
	http.Redirect(nil, nil, "", 422)
	http.StatusText(429)
	http.RedirectHandler("", (301))
	web.StatusText(503)
	_ = StatusText(418)
	http.StatusText(600)
	http.StatusText(http.StatusAccepted)
	http.StatusText(404)
	http.StatusText(200)
	http.StatusText(400)
	http.StatusText(500)
	http.Error(fn2())
	http.StatusText(0x1f6)
	http.StatusText(+(424))
	http.NotFound(nil, nil)
}

func fn2() (http.ResponseWriter, string, int) { return nil, "", 0 }
`
	result := runOnePedanticRule(t, "http-status-literal", input)
	want := []struct {
		text, name, fix string
	}{
		{"506", "http.StatusVariantAlsoNegotiates", "http.StatusVariantAlsoNegotiates"},
		{"422", "http.StatusUnprocessableEntity", "http.StatusUnprocessableEntity"},
		{"429", "http.StatusTooManyRequests", "http.StatusTooManyRequests"},
		{"301", "http.StatusMovedPermanently", "http.StatusMovedPermanently"},
		{"503", "web.StatusServiceUnavailable", "web.StatusServiceUnavailable"},
		{"418", "StatusTeapot", ""},
		{"0x1f6", "http.StatusBadGateway", "http.StatusBadGateway"},
		{"+(424)", "http.StatusFailedDependency", "http.StatusFailedDependency"},
	}
	texts := make([]string, 0, len(want))
	for _, expectation := range want {
		texts = append(texts, expectation.text)
	}
	assertRuleRanges(t, input, result, "http-status-literal", "http-status-literal", texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		fixes := diagnostic.Fixes
		if !strings.HasPrefix(
			diagnostic.Message,
			"should use constant " + want[index].name + " instead of numeric literal ",
		) ||
			diagnostic.Help != "use " + want[index].name {
			t.Fatalf("http-status-literal diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].fix == "" {
			if len(fixes) != 0 {
				t.Fatalf(
					"http-status-literal diagnostic[%d] fixes = %#v",
					index,
					fixes,
				)
			}
			continue
		}
		if len(fixes) != 1 ||
			fixes[0].Name != "use-http-status-constant" ||
			fixes[0].Safety != rules.FixSafe ||
			len(fixes[0].Edits) != 1 ||
			fixes[0].Edits[0].Range != diagnostic.Range ||
			fixes[0].Edits[0].NewText != want[index].fix {
			t.Fatalf("http-status-literal diagnostic[%d] fixes = %#v", index, fixes)
		}
	}
}

func TestInvisibleCharacterLiteralReportsStaticcheckPositivesWithSafeFix(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar (\n" +
		"\ta = \"\a\"\n" +
		"\tb = \"\a\x1a\"\n" +
		"\tc = \"Test\ttest\"\n" +
		"\td = `T\nest`\n" +
		"\te = `Zero\u200bWidth`\n" +
		"\tf = \"\\u200b\"\n" +
		"\tg = \"\U0001F469\U0001F3FD\u200d\U0001F52C\a\"\n" +
		"\th = \"\U0001F469\U0001F3FD\u200d\U0001F52C\a\u200b\"\n" +
		"\ti = \"\U0001F468\u200d\U0001F469\u200d\U0001F466\"\n" +
		"\tj = \"\U0001F3F3\ufe0f\u200d\U0001F308\"\n" +
		"\tk = \"\U0001F3F4\U000E0067\U000E0062\U000E0077\U000E006C\U000E0073\U000E007F\"\n" +
		"\tl = \"x\u202ey\"\n" +
		"\tm = \"\u0600\"\n" +
		"\tn = '\u200b'\n" +
		")\n"
	result := runAdoptionSyntaxRule(t, "invisible-character-literal", input)
	type expectation struct {
		variable, message string
		edits []string
		kept []string
	}
	want := []expectation{
		{
			"a",
			"string literal contains the Unicode control character U+0007, consider using the '\\a' escape sequence instead",
			[]string{`\a`},
			[]string{`\a`},
		},
		{
			"b",
			"string literal contains Unicode control characters, consider using escape sequences instead",
			[]string{`\a`, `\x1a`},
			[]string{`\a\x1a`},
		},
		{
			"e",
			"string literal contains the Unicode format character U+200B, consider using the '\\u200b' escape sequence instead",
			nil,
			nil,
		},
		{
			"g",
			"string literal contains the Unicode control character U+0007, consider using the '\\a' escape sequence instead",
			[]string{`\a`},
			[]string{"\U0001F469\U0001F3FD\u200d\U0001F52C", `\a`},
		},
		{
			"h",
			"string literal contains Unicode format and control characters, consider using escape sequences instead",
			[]string{`\a`, `\u200b`},
			[]string{"\U0001F469\U0001F3FD\u200d\U0001F52C", `\a\u200b`},
		},
		{
			"l",
			"string literal contains the Unicode format character U+202E, consider using the '\\u202e' escape sequence instead",
			[]string{`\u202e`},
			[]string{`x\u202ey`},
		},
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("invisible-character-literal result = %#v", result)
	}
	for index, diagnostic := range result.Diagnostics {
		start := strings.Index(input, "\t" + want[index].variable + " = ") +
			len("\t" + want[index].variable + " = ")
		end := start + strings.Index(input[start:], "\n")
		if diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"write the character as an escape sequence, or remove it" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end {
			t.Fatalf(
				"invisible-character-literal diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		if want[index].edits == nil {
			if len(diagnostic.Fixes) != 0 {
				t.Fatalf(
					"invisible-character-literal diagnostic[%d] fixes = %#v",
					index,
					diagnostic.Fixes,
				)
			}
			continue
		}
		fix := diagnostic.Fixes
		if len(fix) != 1 ||
			fix[0].Name != "escape-invisible-character" ||
			fix[0].Safety != rules.FixSafe ||
			len(fix[0].Edits) != len(want[index].edits) {
			t.Fatalf(
				"invisible-character-literal diagnostic[%d] fixes = %#v",
				index,
				fix,
			)
		}
		fixed := input[start:end]
		for editIndex := len(fix[0].Edits) - 1; editIndex >= 0; editIndex-- {
			edit := fix[0].Edits[editIndex]
			fixed = fixed[:edit.Range.Start - start] +
				edit.NewText +
				fixed[edit.Range.End - start:]
		}
		if fixed != "\"" + strings.Join(want[index].kept, "") + "\"" {
			t.Fatalf("invisible-character-literal fixed literal[%d] = %q", index, fixed)
		}
		for editIndex, edit := range fix[0].Edits {
			if edit.NewText != want[index].edits[editIndex] ||
				edit.Range.Start < start ||
				edit.Range.End > end {
				t.Fatalf(
					"invisible-character-literal edit[%d][%d] = %#v",
					index,
					editIndex,
					edit,
				)
			}
		}
	}
}

func TestStaticcheckStyleRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/style\n\ngo 1.25.0\n")
	body := "\nimport (\n\t\"net/http\"\n\t\"time\"\n)\n\n" +
		"func load() (error, int) { return nil, 0 }\n\n" +
		"var timeoutSecs time.Duration\n\n" +
		"var text = http.StatusText(422)\n\n" +
		"var hidden = \"\a\"\n\n" +
		"func pick(x int) {\n\tswitch x {\n\tcase 1:\n\tdefault:\n\tcase 2:\n\t}\n}\n\n" +
		"func zero(y int) bool { return 0 == y }\n"
	suppressed := strings.
		NewReplacer(
			"\nfunc load",
			"\n//glippy:ignore error-not-last-result -- fixture\nfunc load",
			"\nvar timeoutSecs",
			"\n//glippy:ignore duration-unit-suffix -- fixture\nvar timeoutSecs",
			"\nvar text",
			"\n//glippy:ignore http-status-literal -- fixture\nvar text",
			"\nvar hidden",
			"\n//glippy:ignore invisible-character-literal -- fixture\nvar hidden",
			"\n\tdefault:",
			"\n\t//glippy:ignore default-case-position -- fixture\n\tdefault:",
			"\nfunc zero",
			"\n//glippy:ignore yoda-condition -- fixture\nfunc zero",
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
		"package invalid\n" + body + "\nvar broken string = 1\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(staticcheckStyleRuleIDs))
	for _, ruleID := range staticcheckStyleRuleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := runFixturePackages(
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
		t.Fatalf("style policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != len(staticcheckStyleRuleIDs) {
				t.Fatalf("suppressed style result = %#v", file)
			}
		case "generated.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("generated style result = %#v", file)
			}
		case "invalid.go":
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID != "invisible-character-literal" &&
					diagnostic.RuleID != "default-case-position" {
					t.Fatalf(
						"typed rule ran on an ill-typed package: %#v",
						diagnostic,
					)
				}
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestStaticcheckStyleRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		requirement rules.Requirement
		interests []rules.NodeKind
		fixes []string
	}{
		"error-not-last-result": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
			nil,
		},
		"duration-unit-suffix": {
			rules.RequireTypes,
			[]rules.NodeKind{
				rules.NodeValueSpec,
				rules.NodeFieldList,
				rules.NodeAssignStmt,
			},
			nil,
		},
		"http-status-literal": {
			rules.RequireTypes,
			[]rules.NodeKind{
				rules.NodeCallExpr,
				rules.NodeCompositeLit,
				rules.NodeBinaryExpr,
				rules.NodeSwitchStmt,
			},
			[]string{"use-http-status-constant"},
		},
		"invisible-character-literal": {
			rules.RequireSyntax,
			[]rules.NodeKind{rules.NodeBasicLit},
			[]string{"escape-invisible-character"},
		},
		"default-case-position": {
			rules.RequireSyntax,
			[]rules.NodeKind{rules.NodeSwitchStmt},
			nil,
		},
		"yoda-condition": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeBinaryExpr},
			[]string{"swap-yoda-operands"},
		},
	}
	for _, ruleID := range staticcheckStyleRuleIDs {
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
		fixes := make([]string, 0)
		for _, fix := range metadata.Fixes {
			if fix.Safety != rules.FixSafe {
				t.Fatalf("%s fix %q safety = %q", ruleID, fix.Name, fix.Safety)
			}
			fixes = append(fixes, fix.Name)
		}
		expected := want[ruleID]
		if expected.fixes == nil {
			expected.fixes = []string{}
		}
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != expected.requirement ||
			!reflect.DeepEqual(metadata.NodeInterests, expected.interests) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{rules.CategoryStyle},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			!reflect.DeepEqual(fixes, expected.fixes) {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestStaticcheckStyleRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.TypesRule{
			rules.NewErrorNotLastResultRule().(rules.TypesRule),
			rules.NewDurationUnitSuffixRule().(rules.TypesRule),
			rules.NewHTTPStatusLiteralRule().(rules.TypesRule),
			rules.NewHTTPMethodLiteralRule().(rules.TypesRule),
		} {
		if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, nil) = %#v, %v", rule, findings, err)
		}
	}
	typed := rules.NewTypesContext(
		nil,
		nil,
		nil,
		"",
		nil,
		&types.Info{},
		false,
		rules.OptionSet{},
		nil,
	)
	for _, rule := range
		[]rules.TypesRule{
			rules.NewErrorNotLastResultRule().(rules.TypesRule),
			rules.NewDurationUnitSuffixRule().(rules.TypesRule),
			rules.NewHTTPStatusLiteralRule().(rules.TypesRule),
			rules.NewHTTPMethodLiteralRule().(rules.TypesRule),
		} {
		if findings, err := rule.RunTypes(typed, &ast.Ident{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(ident) = %#v, %v", rule, findings, err)
		}
	}
	syntaxRule := rules.NewInvisibleCharacterLiteralRule().(rules.SyntaxRule)
	if findings, err := syntaxRule.RunSyntax(nil, &ast.BasicLit{});
		err == nil || findings != nil {
		t.Fatalf("invisible-character-literal RunSyntax(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkStaticcheckStyleRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(b, filepath.Join(root, "go.mod"), "module example.com/style\n\ngo 1.25.0\n")
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc load() (error, int) { return nil, 0 }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(staticcheckStyleRuleIDs))
	for _, ruleID := range staticcheckStyleRuleIDs {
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
		result, runErr := runFixturePackages(context.Background(), registry, options, load)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}

func TestHTTPStatusLiteralHonorsAllowedCodes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/status\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"net/http\"\n\nfunc run(w http.ResponseWriter) {\n\thttp.Error(w, \"\", 422)\n\thttp.Error(w, \"\", 404)\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	run := func(allowed []string) (analysis.PackageResult, error) {
		return runFixturePackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"http-status-literal": rules.SeverityWarn,
				},
				RuleOptions: map[string]rules.OptionSet{
					"http-status-literal": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"allowed-codes": rules.StringsOption(
								allowed,
							),
						},
					),
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
			},
		)
	}
	result, err := run([]string{"422"})
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 ||
		diagnostics[0].Message !=
			"should use constant http.StatusNotFound instead of numeric literal 404" {
		t.Fatalf("allowed-codes 422 result = %#v", diagnostics)
	}
	if _, err := run([]string{"0x194"});
		err == nil ||
			!strings.Contains(
				err.Error(),
				`allowed-codes entry "0x194" is not a decimal status code`,
			) {
		t.Fatalf("hexadecimal allowed code error = %v", err)
	}
}
