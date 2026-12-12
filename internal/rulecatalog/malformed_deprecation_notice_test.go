package rulecatalog_test

import (
	"context"
	"reflect"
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

// Close closes.
//
// Deprecated. Use Shutdown.
func Close() {}

// Remove removes.
//
// Deprecated, use Delete.
func Remove() {}

// Legacy is old.
// Depreacted: use Modern.
type Legacy struct {
	// Name is the old name.
	//
	// Derpecated: use Label.
	Name string
}

// Reader reads.
type Reader interface {
	// Read reads. This function is deprecated, call ReadAll.
	Read()
}

const (
	// Old is old; deprecated. Use New instead.
	Old = 1
)

/*
Block is documented with a block comment.

NOTE: deprecated since v2.
*/
var Block = 2

// Typed is [[deprecated]] in favor of Kind.
var Typed = 3

//   Indented is indented with the rest.
//
//   deprecated: use Plain.
var Indented = 4
`
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	want := []string{
		"deprecated: ",
		"DEPRECATED: ",
		"Deprecated. ",
		"Deprecated, ",
		"Depreacted: ",
		"Derpecated: ",
		"This function is deprecated",
		"deprecated. Use New instead",
		"NOTE: deprecated since v2.",
		"[[deprecated]] in favor of Kind.",
		"deprecated: ",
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
			`comment says the identifier is deprecated without a "Deprecated: " paragraph, so pkgsite, gopls and Staticcheck do not recognize it` {
		t.Fatalf("prose diagnostic = %q", prose)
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

// Joined has its notice inside the first paragraph.
// Deprecated: use Split.
func Joined() {}

// Remove explains how deprecated: flags are parsed.
func Remove() {}

// Code shows an example:
//
//	// deprecated: use x
//	call()
func Code() {}

// Mark marks the record as deprecated, use Clear to undo it.
func Mark() {}

// Note keeps a note.
//
// Deprecated:use Other.
func Note() {}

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

func TestMalformedDeprecationNoticeHandlesCRLFBlockComment(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n/*\r\nBlock is documented.\r\n\r\ndeprecated: use Other.\r\n*/\r\nvar Block = 2\r\n"
	result := runMalformedDeprecationNotice(t, "sample.go", input)
	if got := diagnosticNames(input, result);
		!reflect.DeepEqual(got, []string{"deprecated: "}) {
		t.Fatalf("CRLF malformed-deprecation-notice ranges = %#v", got)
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
