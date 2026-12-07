package fix_test

import (
	"reflect"
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// gofmtCleanInput is already gofmt output. glippy fmt rewrites its spacing,
// its one-line struct and its call layout, so it shows which formatter ran.
const gofmtCleanInput = `package sample

import "strings"

type pair struct{ left, right int }

func square(index int) int { return index*index + 1 }

func run(text string) string {
	value := strings.TrimSpace(text)
	return value
}
`

func applyRenameFix(t *testing.T, formatter fixengine.Formatter) fixengine.Result {
	t.Helper()
	file := loadSource(t, gofmtCleanInput)
	options := fixOptions()
	options.Formatter = formatter
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename-value",
				"rename",
				rules.FixSafe,
				edit(gofmtCleanInput, "value := ", "trimmed := "),
				edit(gofmtCleanInput, "return value", "return trimmed"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 || len(result.Rejected) != 0 {
		t.Fatalf("Coordinate() result = %#v", result)
	}
	return result
}

func TestCoordinateGlippyFormatterRewritesTheWholeFileInGlippyDialect(t *testing.T) {
	t.Parallel()

	result := applyRenameFix(t, fixengine.FormatterGlippy)
	want := `package sample

import "strings"

type pair struct {
	left, right int
}

func square(index int) int {
	return index * index + 1
}

func run(text string) string {
	trimmed := strings.TrimSpace(text)
	return trimmed
}
`
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
}

func TestCoordinateGlippyFormatterIsTheZeroValue(t *testing.T) {
	t.Parallel()

	var options fixengine.Options
	if options.Formatter != fixengine.FormatterGlippy {
		t.Fatalf("zero Options.Formatter = %v, want glippy", options.Formatter)
	}
}

func TestCoordinateGofmtFormatterChangesOnlyTheFixedLines(t *testing.T) {
	t.Parallel()

	result := applyRenameFix(t, fixengine.FormatterGofmt)
	want := `package sample

import "strings"

type pair struct{ left, right int }

func square(index int) int { return index*index + 1 }

func run(text string) string {
	trimmed := strings.TrimSpace(text)
	return trimmed
}
`
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
}

func TestCoordinateGofmtFormatterNormalizesOnlyWhatGofmtNormalizes(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){first()}\n"
	file := loadSource(t, input)
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rename",
				rules.FixSafe,
				edit(input, "first", "primary"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "package sample\n\nfunc run() { primary() }\n"
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
}

func TestCoordinateGofmtFormatterPlacesARequiredImportLikeGoimports(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"

	"example.com/other"
)

func run(text string) string { return other.Wrap(strings.TrimSpace(text), 0) }
`
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, ", 0)", ", net.IPv4len)"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, options)
	if err != nil {
		t.Fatal(err)
	}
	want := `package sample

import (
	"net"
	"strings"

	"example.com/other"
)

func run(text string) string { return other.Wrap(strings.TrimSpace(text), net.IPv4len) }
`
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
	wantChanges := []fixengine.ImportChange{
		{Action: fixengine.ImportAdd, Path: "net", Name: "net"},
	}
	if !reflect.DeepEqual(result.ImportChanges, wantChanges) {
		t.Fatalf(
			"Coordinate() import changes = %#v, want %#v",
			result.ImportChanges,
			wantChanges,
		)
	}
}

func TestCoordinateGofmtFormatterStillRunsFixValidation(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { first() }\n"
	file := loadSource(t, input)
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	var validated string
	options.Validate = func(formatted *source.File) error {
		validated = string(formatted.Bytes())
		return nil
	}
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rename",
				rules.FixSafe,
				edit(input, "first", "primary"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if validated != string(result.Bytes) ||
		validated != "package sample\n\nfunc run() { primary() }\n" {
		t.Fatalf("validated %q, result %q", validated, result.Bytes)
	}
}

func TestFormatterParsesItsStableNames(t *testing.T) {
	t.Parallel()

	for name, want := range
		map[string]fixengine.Formatter{
			"glippy": fixengine.FormatterGlippy,
			"gofmt": fixengine.FormatterGofmt,
		} {
		got, valid := fixengine.ParseFormatter(name)
		if !valid || got != want || got.String() != name {
			t.Fatalf("ParseFormatter(%q) = %v, %t", name, got, valid)
		}
	}
	for _, name := range []string{"", "goimports", "Gofmt"} {
		if _, valid := fixengine.ParseFormatter(name); valid {
			t.Fatalf("ParseFormatter(%q) accepted", name)
		}
	}
}

func TestCoordinateGofmtFormatterGroupsALoneImportLikeGoimports(t *testing.T) {
	t.Parallel()

	for name, test := range
		map[string]struct {
			input string
			requirement rules.ImportRequirement
			want string
		}{
			"lone import": {
				input: "package sample\n\nimport \"strings\"\n\nfunc run(text string) (string, int) { return strings.TrimSpace(text), 0 }\n",
				requirement: rules.ImportRequirement{Path: "net", Name: "net"},
				want: "package sample\n\nimport (\n\t\"net\"\n\t\"strings\"\n)\n\nfunc run(text string) (string, int) { return strings.TrimSpace(text), net.IPv4len }\n",
			},
			"no import": {
				input: "package sample\n\nfunc run(text string) (string, int) { return text, 0 }\n",
				requirement: rules.ImportRequirement{Path: "net", Name: "net"},
				want: "package sample\n\nimport \"net\"\n\nfunc run(text string) (string, int) { return text, net.IPv4len }\n",
			},
			"named import": {
				input: "package sample\n\nfunc run(text string) (string, int) { return text, 0 }\n",
				requirement: rules.ImportRequirement{Path: "net", Name: "network"},
				want: "package sample\n\nimport network \"net\"\n\nfunc run(text string) (string, int) { return text, network.IPv4len }\n",
			},
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				file := loadSource(t, test.input)
				selected := selection(
					file,
					"use-net-constant",
					"replace-zero",
					rules.FixSafe,
					edit(
						test.input,
						", 0 }",
						", " + test.requirement.Name + ".IPv4len }",
					),
				)
				selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
					test.requirement,
				}
				options := fixOptions()
				options.Formatter = fixengine.FormatterGofmt
				result, err := fixengine.Coordinate(
					file,
					[]fixengine.Selection{selected},
					options,
				)
				if err != nil {
					t.Fatal(err)
				}
				if string(result.Bytes) != test.want {
					t.Fatalf(
						"Coordinate() bytes = %q, want %q",
						result.Bytes,
						test.want,
					)
				}
			},
		)
	}
}

func TestCoordinateGofmtFormatterPrunesAnImportAFixLeavesUnused(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"strings"
)

func run(text string) string { return fmt.Sprint(strings.TrimSpace(text)) }
`
	file := loadSource(t, input)
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"drop-sprint",
				"rewrite",
				rules.FixSafe,
				edit(
					input,
					"fmt.Sprint(strings.TrimSpace(text))",
					"strings.TrimSpace(text)",
				),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := `package sample

import (
	"strings"
)

func run(text string) string { return strings.TrimSpace(text) }
`
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
}

func TestCoordinateRejectsAnUnknownFormatter(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { first() }\n"
	file := loadSource(t, input)
	options := fixOptions()
	options.Formatter = fixengine.Formatter(99)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rename",
				rules.FixSafe,
				edit(input, "first", "primary"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Bytes) != input ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Message !=
			"fixed source did not format: unknown fix formatter Formatter(99)" {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

func coordinateGofmtRename(t *testing.T, input string) fixengine.Result {
	t.Helper()
	file := loadSource(t, input)
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rename",
				rules.FixSafe,
				edit(input, "first", "primary"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCoordinateGofmtFormatterLeavesUntouchedImportsByteIdentical(t *testing.T) {
	t.Parallel()

	for name, imports := range
		map[string]string{
			"separate declarations": "import \"strings\"\n\nimport \"fmt\"\n",
			"third party before standard library": "import (\n\t\"example.com/other\"\n\t\"fmt\"\n\t\"strings\"\n)\n",
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				input := "package sample\n\n" +
					imports +
					"\nfunc run() { first() }\n"
				result := coordinateGofmtRename(t, input)
				want := "package sample\n\n" +
					imports +
					"\nfunc run() { primary() }\n"
				if len(result.Applied) != 1 || string(result.Bytes) != want {
					t.Fatalf(
						"Coordinate() = %#v, bytes %q, want %q",
						result,
						result.Bytes,
						want,
					)
				}
			},
		)
	}
}

func TestCoordinateGofmtFormatterRejectsAFixWhenGofmtMovesASuppression(t *testing.T) {
	t.Parallel()

	// gofmt sorts "strings" above "zz", so the directive would own a
	// different import.
	input := "package sample\n\n" +
		"import (\n" +
		"\t//glippy:ignore deprecated-import -- keep until the migration\n" +
		"\t\"zz\"\n" +
		"\t\"strings\"\n" +
		")\n\n" +
		"func run() { first() }\n"
	result := coordinateGofmtRename(t, input)
	if string(result.Bytes) != input ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		!strings.Contains(result.Rejected[0].Message, "suppression owned text changed") {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateGofmtFormatterKeepsASortedSuppressionInPlace(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"import (\n" +
		"\t\"example.com/legacy\"\n" +
		"\t//glippy:ignore deprecated-import -- keep until the migration\n" +
		"\t\"io/ioutil\"\n" +
		")\n\n" +
		"func run() { first(); legacy.Use(); _ = ioutil.Discard }\n"
	result := coordinateGofmtRename(t, input)
	want := strings.Replace(input, "first()", "primary()", 1)
	if len(result.Applied) != 1 || string(result.Bytes) != want {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateGofmtFormatterKeepsAByteOrderMark(t *testing.T) {
	t.Parallel()

	input := "\xef\xbb\xbfpackage sample\n\nfunc run() { first() }\n"
	result := coordinateGofmtRename(t, input)
	want := "\xef\xbb\xbfpackage sample\n\nfunc run() { primary() }\n"
	if len(result.Applied) != 1 || string(result.Bytes) != want {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateGofmtFormatterRejectsAFixWhenGofmtReordersComments(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"import (\n" +
		"\t\"zz\"      // second\n" +
		"\t\"strings\" // first\n" +
		")\n\n" +
		"func run() { first() }\n"
	result := coordinateGofmtRename(t, input)
	if string(result.Bytes) != input ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		!strings.Contains(
			result.Rejected[0].Message,
			"gofmt changed comment text or order",
		) {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func coordinateGofmtImport(t *testing.T, input string) fixengine.Result {
	t.Helper()
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "_ = 0", "_ = net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	options := fixOptions()
	options.Formatter = fixengine.FormatterGofmt
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCoordinateGofmtFormatterRejectsAnImportPlacementThatMovesASuppression(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"import (\n" +
		"\t//glippy:ignore deprecated-import -- keep until the migration\n" +
		"\t\"zz\"\n" +
		"\t\"strings\"\n" +
		")\n\n" +
		"func run() { _ = 0 }\n"
	result := coordinateGofmtImport(t, input)
	if string(result.Bytes) != input ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		!strings.Contains(result.Rejected[0].Message, "suppression owned text changed") {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateGofmtFormatterKeepsAByteOrderMarkWhenAddingAnImport(t *testing.T) {
	t.Parallel()

	input := "\xef\xbb\xbfpackage sample\n\nfunc run() { _ = 0 }\n"
	result := coordinateGofmtImport(t, input)
	want := "\xef\xbb\xbfpackage sample\n\nimport \"net\"\n\nfunc run() { _ = net.IPv4len }\n"
	if len(result.Applied) != 1 || string(result.Bytes) != want {
		t.Fatalf("Coordinate() = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateGofmtFormatterAddsAnImportUnderAFileOrRangeSuppression(t *testing.T) {
	t.Parallel()

	for name, test := range
		map[string]struct {
			input string
			want string
		}{
			"file suppression with a lone import": {
				input: "//glippy:ignore-file unused -- generated\n\npackage sample\n\n" +
					"import \"strings\"\n\n" +
					"func run(text string) { _ = strings.TrimSpace(text); _ = 0 }\n",
				want: "//glippy:ignore-file unused -- generated\n\npackage sample\n\n" +
					"import (\n\t\"net\"\n\t\"strings\"\n)\n\n" +
					"func run(text string) { _ = strings.TrimSpace(text); _ = net.IPv4len }\n",
			},
			"range suppression around grouped imports": {
				input: "package sample\n\n" +
					"//glippy:ignore-start unused -- generated\n" +
					"import (\n\t\"strings\"\n)\n\n" +
					"//glippy:ignore-end unused\n\n" +
					"func run(text string) { _ = strings.TrimSpace(text); _ = 0 }\n",
				want: "package sample\n\n" +
					"//glippy:ignore-start unused -- generated\n" +
					"import (\n\t\"net\"\n\t\"strings\"\n)\n\n" +
					"//glippy:ignore-end unused\n\n" +
					"func run(text string) { _ = strings.TrimSpace(text); _ = net.IPv4len }\n",
			},
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				result := coordinateGofmtImport(t, test.input)
				if len(result.Applied) != 1 || string(result.Bytes) != test.want {
					t.Fatalf(
						"Coordinate() = %#v, bytes %q, want %q",
						result,
						result.Bytes,
						test.want,
					)
				}
			},
		)
	}
}
