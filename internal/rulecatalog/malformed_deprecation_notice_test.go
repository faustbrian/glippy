package rulecatalog_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestMalformedDeprecationNoticeReportsUnrecognizedNotices(t *testing.T) {
	t.Parallel()

	input := `// Package sample is a fixture.
//
// deprecated: use package other.
package sample

// Open opens a path.
//
// DEPRECATED: use OpenFile.
func Open() {}

// Remove removes.
//
// deprecated, use Delete instead.
func Remove() {}

// Legacy is old.
// Depreacted: use Modern.
type Legacy struct {
	// Name is the old name.
	//
	// derpecated: use Label.
	Name string
	// Kind is the old kind.
	//
	// Deprected: use Type.
	Kind string
}

// Reader reads.
type Reader interface {
	// Read reads.
	// This function is deprecated, call ReadAll.
	Read()
}

const (
	// Old is old.
	// Deprecated! Use New instead.
	Old = 1
	// Older is older.
	// deprecated use New.
	Older = 2
	// Oldest is oldest.
	//
	// Deprecated. Use New.
	Oldest = 3
)

/*
Block is documented with a block comment.

NOTE: deprecated since v2.
*/
var Block = 2

// [[deprecated]] in favor of Kind.
var Typed = 3

//   Indented is indented with the rest.
//
//   deprecated in 1.8: use Plain.
var Indented = 4

// Joined has its notice inside the first paragraph.
// Deprecated: use Split.
func Joined() {}

// Comma is old.
//
// Deprecated, use Period.
func Comma() {}

// Ended is old.
//
// Deprecated: Use Started.
//
// deprecated in v3 as well.
func Ended() {}

// Inline is old.
//go:noinline
// Deprecated: Use Outline.
func Inline() {}
`
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	want := []string{
		"deprecated: ",
		"DEPRECATED: ",
		"deprecated, ",
		"Depreacted: ",
		"derpecated: ",
		"Deprected: ",
		"This function is deprecated",
		"Deprecated! Use",
		"deprecated use",
		"Deprecated. Use",
		"NOTE: deprecated",
		"[[deprecated]]",
		"deprecated in",
		"Deprecated:",
		"Deprecated, ",
		"deprecated in",
		"Deprecated:",
	}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("malformed-deprecation-notice ranges = %#v, want %#v", got, want)
	}
	first := result.Diagnostics[0]
	if first.RuleID != "malformed-deprecation-notice" ||
		first.Message !=
			`deprecation notice starts with "deprecated: " instead of "Deprecated: ", so pkgsite, gopls and Staticcheck do not recognize it` ||
		first.Help !=
			`start a paragraph with "Deprecated: " followed by the replacement or the reason` ||
		len(first.Fixes) != 0 {
		t.Fatalf("prefix diagnostic = %#v", first)
	}
	if prose := result.Diagnostics[6].Message;
		prose !=
			"this line describes a deprecation in a form that pkgsite, gopls and Staticcheck do not recognize" {
		t.Fatalf("prose diagnostic = %q", prose)
	}
	if paragraph := result.Diagnostics[13].Message;
		paragraph !=
			`"Deprecated: " does not start a paragraph, so pkgsite, gopls and Staticcheck do not recognize the notice` {
		t.Fatalf("paragraph diagnostic = %q", paragraph)
	}
}

func TestMalformedDeprecationNoticeIgnoresRecognizedNoticesAndOtherText(t *testing.T) {
	t.Parallel()

	input := `// Package sample is a fixture.
package sample

// Open opens a path.
//
// Deprecated: Use OpenFile. This function is deprecated since v2.
func Open() {}

// Close closes.
//
// Deprecated:
func Close() {}

// Short is deprecated:
var Short = 1

// Brief.
func Brief() {}

// Remove explains how deprecated: flags are parsed.
func Remove() {}

// Code shows an example:
//
//	// deprecated: use x
//	call()
func Code() {}

// Spaced shows an example indented with spaces:
//
//  deprecated: use y
func Spaced() {}

// Attr parses C++ attributes such as [[deprecated]] and [[nodiscard]].
func Attr() {}

// IsDeprecated reports whether this type is deprecated.
func IsDeprecated() {}

// Columns lists the fields (note: deprecated columns are omitted).
func Columns() {}

// Status reports whether the API version is
// deprecated. It returns false for unknown versions.
func Status() {}

// Note keeps a note.
//
// Deprecated:use Other.
func Note() {}

// Lifecycle reports whether the version is active,
// deprecated, or retired.
func Lifecycle() {}

// Directed is old.
//
//go:noinline
// Deprecated: Use Other.
func Directed() {}

// Wrapped is old.
//
// Deprecated: Use Bar, added when Wrapped was
// deprecated in v2.
func Wrapped() {}

func local() {
	// deprecated: use other.
	var value = 1
	_ = value
}

/*
Block is fine.

Deprecated: Use Other.
*/
var Block = 2
`
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("malformed-deprecation-notice diagnostics = %#v", result.Diagnostics)
	}
}

func TestMalformedDeprecationNoticeReportsEveryGocriticForm(t *testing.T) {
	t.Parallel()

	openings := []string{
		"Dprecated: ",
		"Derecated: ",
		"Depecated: ",
		"Depekated: ",
		"Deprcated: ",
		"Depreated: ",
		"Deprected: ",
		"Deprecaed: ",
		"Deprecatd: ",
		"Deprecate: ",
		"Derpecate: ",
		"Derpecated: ",
		"Depreacted: ",
		"this type is deprecated",
		"this function is deprecated",
		"[[deprecated]]",
		"note: deprecated",
		"deprecated in",
		"deprecated. use",
		"deprecated! use",
		"deprecated use",
	}
	for _, opening := range openings {
		for _, written := range
			[]string{opening, strings.ToLower(opening), strings.ToUpper(opening)} {
			input := "package sample\n\n// Old is old.\n//\n// " +
				written +
				" the replacement here.\nfunc Old() {}\n"
			result := runMalformedDeprecationNotice(t, "sample.go", input)
			if got := diagnosticNames(input, result);
				!reflect.DeepEqual(got, []string{written}) {
				t.Fatalf("malformed-deprecation-notice for %q = %#v", written, got)
			}
		}
	}
}

func TestMalformedDeprecationNoticeHonorsSuppressionsAndGeneratedFiles(t *testing.T) {
	t.Parallel()

	suppressed := runMalformedDeprecationNotice(
		t,
		"sample.go",
		`package sample

//glippy:ignore malformed-deprecation-notice -- kept for an old generator
// deprecated: use New.
func Old() {}
`,
	)
	if len(suppressed.Diagnostics) != 0 ||
		len(suppressed.Suppressed) != 1 ||
		suppressed.Suppressed[0].Diagnostic.RuleID != "malformed-deprecation-notice" {
		t.Fatalf("suppressed malformed-deprecation-notice result = %#v", suppressed)
	}
	generated := runMalformedDeprecationNotice(
		t,
		"generated.go",
		"// Code generated by fixture. DO NOT EDIT.\n\npackage sample\n\n// deprecated: use New.\nfunc Generated() {}\n",
	)
	if len(generated.Diagnostics) != 0 || len(generated.Suppressed) != 0 {
		t.Fatalf("generated malformed-deprecation-notice result = %#v", generated)
	}
}

func TestMalformedDeprecationNoticeHandlesCRLFBlockComment(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n/*\r\nBlock is documented.\r\n\r\ndeprecated: use Other.\r\n*/\r\nvar Block = 2\r\n"
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	if got := diagnosticNames(input, result);
		!reflect.DeepEqual(got, []string{"deprecated: "}) {
		t.Fatalf("CRLF malformed-deprecation-notice ranges = %#v", got)
	}
}

func TestMalformedDeprecationNoticeFindsOpeningsSplitByCarriageReturns(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n// Old is old.\n//\n// deprecated:\r use New.\nfunc Old() {}\n"
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	if got := diagnosticNames(input, result);
		!reflect.DeepEqual(got, []string{"deprecated:\r "}) {
		t.Fatalf("carriage-return malformed-deprecation-notice ranges = %#v", got)
	}
}

func TestMalformedDeprecationNoticeMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"malformed-deprecation-notice": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 malformed-deprecation-notice selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("malformed-deprecation-notice")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySuspicious, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("malformed-deprecation-notice metadata = %#v, found = %v", metadata, found)
	}
}

func TestMalformedDeprecationNoticeRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewMalformedDeprecationNoticeRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func runMalformedDeprecationNotice(t testing.TB, path string, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"malformed-deprecation-notice": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestMalformedDeprecationNoticeReportsTabAfterMarker(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"// Tabbed is old.\n//\n// Deprecated:\tUse New.\nfunc Tabbed() {}\n\n" +
		"// Spaced is old.\n//\n// Deprecated:\t Use New.\nfunc Spaced() {}\n\n" +
		"// Lower is old.\n//\n// deprecated:\tuse New.\nfunc Lower() {}\n\n" +
		"// Joined is old.\n// Deprecated:\tUse New.\nfunc Joined() {}\n\n" +
		"// TabbedComment is old.\n//\n//\tDeprecated is shown in a code block.\n//\n// Deprecated:\tUse New.\nfunc TabbedComment() {}\n"
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	want := []string{
		"Deprecated:\t",
		"Deprecated:\t",
		"deprecated:\t",
		"Deprecated:",
		"Deprecated:\t",
	}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("tab malformed-deprecation-notice ranges = %#v, want %#v", got, want)
	}
	if joined := result.Diagnostics[3].Message;
		joined !=
			`"Deprecated: " does not start a paragraph, so pkgsite, gopls and Staticcheck do not recognize the notice` {
		t.Fatalf("joined tab diagnostic = %q", joined)
	}
	for index, diagnostic := range result.Diagnostics {
		if index == 3 {
			continue
		}
		if !strings.HasSuffix(
			diagnostic.Message,
			`, but pkgsite, gopls and Staticcheck need a space after "Deprecated:" to recognize the notice`,
		) {
			t.Fatalf("tab diagnostic message = %q", diagnostic.Message)
		}
	}
	if first := result.Diagnostics[0].Message;
		first !=
			`deprecation notice separates "Deprecated:\t" from its text with a tab, but pkgsite, gopls and Staticcheck need a space after "Deprecated:" to recognize the notice` {
		t.Fatalf("tab diagnostic = %q", first)
	}
}

func TestMalformedDeprecationNoticeIgnoresRecognizedTabForms(t *testing.T) {
	t.Parallel()

	// doc.Text keeps a tab after the colon, so "Deprecated: \tUse" still
	// starts with "Deprecated: " and tools recognize it. A bare marker and
	// tab is too short for a notice once trailing white space is removed.
	input := "package sample\n\n" +
		"// Spaced is old.\n//\n// Deprecated: Use New.\nfunc Spaced() {}\n\n" +
		"// SpaceTab is old.\n//\n// Deprecated: \tUse New.\nfunc SpaceTab() {}\n\n" +
		"// Code shows an example:\n//\n//\tDeprecated:\tUse New.\nfunc Code() {}\n\n" +
		"// Bare is old.\n//\n// Deprecated:\t\nfunc Bare() {}\n\n" +
		"// LowerBare is old.\n//\n// deprecated:\t\nfunc LowerBare() {}\n"
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("recognized tab forms diagnostics = %#v", result.Diagnostics)
	}
}
