package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestUndocumentedMustCallReportsRuntimeMustCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/netip"
	"regexp"
	"text/template"
)

type Config struct{ values map[string]string }

func (c *Config) MustGet(key string) string { return c.values[key] }

func (c Config) Must() string { return "" }

func Must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func MustLoad() Config { return Config{} }

var handler = func(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

func run(pattern string, config *Config, text string) {
	_ = regexp.MustCompile(pattern)
	_ = config.MustGet("key")
	_ = config.Must()
	_ = Must(netip.ParseAddr(text))
	_ = Must[netip.Addr](netip.ParseAddr(text))
	_ = MustLoad()
	_ = template.Must(template.New("x").Parse(text))
	// Panic:
	_ = regexp.MustCompile(pattern + "x")
	go func() {
		_ = regexp.MustCompilePOSIX(pattern)
	}()
	// An unrelated comment.
	_ = netip.MustParseAddr(text)
	_ = template.Must(nil, nil) // Panic: a nil error never panics.
	_ = regexp.MustCompile(text)
	// See Panic: below.
	// Panic:
	_ = netip.MustParsePrefix(text)
}

var registered = func() map[string]func(string) {
	handlers := map[string]func(string){}
	handlers["a"] = func(value string) { _ = regexp.MustCompile(value) }
	return handlers
}()

func init() {
	registered["b"] = func(value string) { _ = netip.MustParseAddr(value) }
}

func MustStart(pattern string) {
	go func() { _ = regexp.MustCompile(pattern) }()
}
`
	result := runOnePedanticRule(t, "undocumented-must-call", input)
	want := []string{
		"regexp.MustCompile",
		"regexp.MustCompile",
		"config.MustGet",
		"config.Must",
		"Must",
		"Must[netip.Addr]",
		"MustLoad",
		"template.Must",
		"regexp.MustCompile",
		"regexp.MustCompilePOSIX",
		"netip.MustParseAddr",
		"regexp.MustCompile",
		"netip.MustParsePrefix",
		"regexp.MustCompile",
		"netip.MustParseAddr",
		"regexp.MustCompile",
	}
	assertRuleRanges(t, input, result, "undocumented-must-call", "undocumented-must-call", want)
	wantNames := []string{
		"regexp.MustCompile",
		"regexp.MustCompile",
		"Config.MustGet",
		"Config.Must",
		"sample.Must",
		"sample.Must",
		"sample.MustLoad",
		"template.Must",
		"regexp.MustCompile",
		"regexp.MustCompilePOSIX",
		"netip.MustParseAddr",
		"regexp.MustCompile",
		"netip.MustParsePrefix",
		"regexp.MustCompile",
		"netip.MustParseAddr",
		"regexp.MustCompile",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"call to " + wantNames[index] + " can panic and has no // Panic: comment" ||
			diagnostic.Help !=
				"add a // Panic: comment that says why the call cannot panic, or call the variant that returns an error" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("undocumented-must-call diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUndocumentedMustCallIgnoresDocumentedInitializationAndOtherCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/netip"
	"regexp"
	"testing"
)

func MustCompileFor(t testing.TB, pattern string) *regexp.Regexp { return nil }

func MustCompileForT(t *testing.T, pattern string) *regexp.Regexp { return nil }

const constantPattern = "^a+$"

var compiled = regexp.MustCompile(constantPattern)

var built = func() *regexp.Regexp {
	return regexp.MustCompile(dynamicPattern())
}()

var runtimeConfig = map[string]*regexp.Regexp{"x": regexp.MustCompile(dynamicPattern())}

func dynamicPattern() string { return "x" }

func init() {
	_ = regexp.MustCompile(dynamicPattern())
}

type Config struct{}

func (Config) Mustache() string { return "" }

func (Config) Mustx() {}

func Mustard(value string) string { return value }

func MustParse(text string) netip.Addr {
	return netip.MustParseAddr(text)
}

func (Config) MustResolve(text string) netip.Addr {
	return netip.MustParseAddr(text)
}

type helper struct{ MustGet func(string) string }

func run(pattern string, config Config, h helper, text string) {
	_ = regexp.MustCompile("^b+$")
	_ = regexp.MustCompile(constantPattern + "c")
	// Panic: pattern was compiled by Validate before run is called.
	_ = regexp.MustCompile(pattern)
	_ = regexp.MustCompile(pattern) // Panic: validated above.
	// Panic:
	// Validate rejects addresses that do not parse.
	_ = netip.MustParseAddr(text)
	value := struct{ address netip.Addr }{
		// Panic: text is a literal address from the allow list.
		address: netip.MustParseAddr(text),
	}
	_ = value
	/* Panic: the pattern comes from the compiled-in table. */
	_ = regexp.MustCompile(pattern)
	if address := netip.MustParseAddr( // Panic: validated by the caller.
		text,
	); address.IsValid() {
		return
	}
	_ = config.Mustache()
	_ = config.Mustx
	_ = MustCompileFor(nil, pattern)
	_ = MustCompileForT(nil, pattern)
	_ = Mustard(text)
	_ = h.MustGet(text)
	_ = regexp.Compile
}
`
	result := runOnePedanticRule(t, "undocumented-must-call", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("undocumented-must-call negative result = %#v", result.Files)
	}
}

func TestUndocumentedMustCallHonorsTestsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/undocumentedmust\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "regexp"

func suppressed(pattern string) *regexp.Regexp {
	//glippy:ignore undocumented-must-call -- pattern comes from a reviewed table
	return regexp.MustCompile(pattern)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import "regexp"

func helper(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "regexp"

func generated(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "regexp"

func invalid(pattern string) *regexp.Regexp {
	var broken string = 1
	_ = broken
	return regexp.MustCompile(pattern)
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	run := func(includeTests bool) analysis.PackageResult {
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"undocumented-must-call": rules.SeverityError,
				},
				RuleOptions: map[string]rules.OptionSet{
					"undocumented-must-call": rules.NewOptionSet(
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
		if runErr != nil {
			t.Fatal(runErr)
		}
		return result
	}
	for _, includeTests := range []bool{false, true} {
		result := run(includeTests)
		if len(result.Files) != 4 || len(result.LoadDiagnostics) == 0 {
			t.Fatalf("undocumented-must-call policy result = %#v", result)
		}
		for _, file := range result.Files {
			switch filepath.Base(file.Path) {
			case "suppressed.go":
				if len(file.Diagnostics) != 0 ||
					len(file.Suppressed) != 1 ||
					file.Suppressed[0].Diagnostic.RuleID !=
						"undocumented-must-call" ||
					file.Suppressed[0].Diagnostic.Severity !=
						rules.SeverityError {
					t.Fatalf(
						"suppressed undocumented-must-call result = %#v",
						file,
					)
				}
			case "sample_test.go":
				want := 0
				if includeTests {
					want = 1
				}
				if len(file.Diagnostics) != want {
					t.Fatalf(
						"include-tests=%v undocumented-must-call result = %#v",
						includeTests,
						file,
					)
				}
			case "generated.go", "invalid.go":
				if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
					t.Fatalf(
						"excluded undocumented-must-call result = %#v",
						file,
					)
				}
			default:
				t.Fatalf("unexpected policy file %q", file.Path)
			}
		}
	}
}

func TestUndocumentedMustCallMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"undocumented-must-call": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 undocumented-must-call selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("undocumented-must-call")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySafety, rules.CategoryMaintainability},
		) ||
		len(metadata.Options) != 1 ||
		metadata.Options[0].Name != "include-tests" ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("undocumented-must-call metadata = %#v, found = %v", metadata, found)
	}
}

func TestUndocumentedMustCallRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewUndocumentedMustCallRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkUndocumentedMustCallPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"undocumented-must-call",
		"package sample\nimport \"regexp\"\nfunc run(pattern string) { _ = regexp.MustCompile(pattern) }\n",
	)
}
