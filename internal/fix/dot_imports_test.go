package fix_test

import (
	"reflect"
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
)

// dotFixOptions records types for the file: the package names of its
// imports and the exports of the packages it dot-imports.
func dotFixOptions(exports map[string][]string) fixengine.Options {
	options := typedFixOptions(map[string]string{"fmt": "fmt", "strings": "strings"})
	options.DotImportExports = exports
	return options
}

var fmtExports = map[string][]string{"fmt": {"Println", "Sprint", "Sprintf", "Stringer"}}

func TestCoordinateRemovesADotImportTheFixLeftUnused(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	. "fmt"
	"strings"
)

func run(text string) (int, string) {
	return len(Sprint("text")), strings.TrimSpace(text)
}
`
	result := coordinateRemoval(t, input, `len(Sprint("text"))`, dotFixOptions(fmtExports))
	want := []fixengine.ImportChange{{Action: fixengine.ImportRemove, Path: "fmt", Name: "."}}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		strings.Contains(string(result.Bytes), `"fmt"`) ||
		!strings.Contains(string(result.Bytes), `"strings"`) {
		t.Fatalf("Coordinate() dot import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateRemovesTheWholeDeclarationOfAnUnusedDotImport(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int { return len(Sprintf("text")) }
`
	result := coordinateRemoval(t, input, `len(Sprintf("text"))`, dotFixOptions(fmtExports))
	if len(result.ImportChanges) != 1 || strings.Contains(string(result.Bytes), "import") {
		t.Fatalf("Coordinate() dot import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateKeepsADotImportThatStaysUsed(t *testing.T) {
	t.Parallel()

	for name, input := range
		map[string]string{
			"call": `package sample

import . "fmt"

func run() int {
	Println("kept")
	return len(Sprint("text"))
}
`,
			"value": `package sample

import . "fmt"

var print = Println

func run() int { return len(Sprint("text")) }
`,
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()
				result := coordinateRemoval(
					t,
					input,
					`len(Sprint("text"))`,
					dotFixOptions(fmtExports),
				)
				if len(result.ImportChanges) != 0 ||
					!strings.Contains(string(result.Bytes), `import . "fmt"`) {
					t.Fatalf(
						"Coordinate() dot import result = %#v, bytes %q",
						result,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinateRemovesADotImportWhoseOnlyRemainingNameIsLocal(t *testing.T) {
	t.Parallel()

	// A selector's name, a local that shadows an export, and an object of
	// a package whose path is the dot import's own are none of them uses.
	input := `package fmt

import . "fmt"

type box struct{ Println int }

func helper() {}

func run(value box) int {
	Println := value.Println
	helper()
	return Println + len(Sprint("text"))
}
`
	result := coordinateRemoval(t, input, `len(Sprint("text"))`, dotFixOptions(fmtExports))
	if len(result.ImportChanges) != 1 || strings.Contains(string(result.Bytes), "import") {
		t.Fatalf("Coordinate() dot import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateRemovesADotImportBesideANamedImportOfItsPath(t *testing.T) {
	t.Parallel()

	// A selector through the named import is that import's use, not the
	// dot import's, even though its name is one of the dot import's exports.
	input := `package sample

import (
	. "fmt"
	format "fmt"
)

func run() int {
	format.Println("kept")
	return len(Sprint("text"))
}
`
	result := coordinateRemoval(t, input, `len(Sprint("text"))`, dotFixOptions(fmtExports))
	want := []fixengine.ImportChange{{Action: fixengine.ImportRemove, Path: "fmt", Name: "."}}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		!strings.Contains(string(result.Bytes), `format "fmt"`) {
		t.Fatalf("Coordinate() dot import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateLeavesADotImportWithUnknownExportsToValidation(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int { return len(Sprint("text")) }
`
	for name, exports := range
		map[string]map[string][]string{
			"unrecorded": nil,
			"other path": {"strings": {"TrimSpace"}},
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()
				result := coordinateRemoval(
					t,
					input,
					`len(Sprint("text"))`,
					dotFixOptions(exports),
				)
				if len(result.ImportChanges) != 0 {
					t.Fatalf("Coordinate() dot import result = %#v", result)
				}
			},
		)
	}
}

func TestCoordinateKeepsAPathThatIsDotImportedTwice(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

import . "fmt"

func run() int { return len(Sprint("text")) }
`
	result := coordinateRemoval(t, input, `len(Sprint("text"))`, dotFixOptions(fmtExports))
	if len(result.ImportChanges) != 0 {
		t.Fatalf("Coordinate() dot import result = %#v", result)
	}
}

func TestCoordinateKeepsADotImportTheOriginalDidNotUse(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int { return len("text") }
`
	result := coordinateRemoval(t, input, `len("text")`, dotFixOptions(fmtExports))
	if len(result.ImportChanges) != 0 {
		t.Fatalf("Coordinate() dot import result = %#v", result)
	}
}

func TestCoordinateRejectsAnUntypedFixThatMayRemoveADotImportUse(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int {
	Println("kept")
	return len(Sprint("text"))
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-use",
				"rewrite",
				"safe",
				edit(input, `len(Sprint("text"))`, "4"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(
			result.Rejected[0].Message,
			`cannot prove whether dot import "fmt" is still used`,
		) ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() untyped dot import result = %#v", result)
	}
}

func TestCoordinateAppliesAnUntypedFixThatKeepsEveryDotImportCandidate(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int {
	Println("kept")
	return len("text")
}
`
	result := coordinateRemoval(t, input, `len("text")`, fixOptions())
	if len(result.ImportChanges) != 0 ||
		!strings.Contains(string(result.Bytes), `import . "fmt"`) {
		t.Fatalf("Coordinate() untyped dot import result = %#v", result)
	}
}

func TestCoordinateAppliesAnUntypedDotImportFixThatRemovesALocal(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int {
	Println("kept")
	value := 4
	return value
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"inline-value",
				"rewrite",
				"safe",
				edit(input, "value := 4\n\treturn value", "return 4"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 || !strings.Contains(string(result.Bytes), "return 4") {
		t.Fatalf("Coordinate() untyped dot import result = %#v", result)
	}
}

func TestCoordinateKeepsADotImportUsedOnlyAsAnEmbeddedFieldOrArrayLength(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input string
		exports map[string][]string
	}{
		"embedded field": {
			`package sample

import . "fmt"

type wrapped struct{ Stringer }

func run() int { return len(Sprint("text")) }
`,
			fmtExports,
		},
		"embedded pointer field": {
			`package sample

import . "fmt"

type wrapped struct{ *Stringer }

func run() int { return len(Sprint("text")) }
`,
			fmtExports,
		},
		"array length": {
			`package sample

import . "example.com/lib"

var buffer [Size]byte

func run() int { return len(Sprint("text")) }
`,
			map[string][]string{"example.com/lib": {"Size", "Sprint"}},
		},
	}
	for name, test := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()
				options := dotFixOptions(test.exports)
				options.PackageNames["example.com/lib"] = "lib"
				result := coordinateRemoval(
					t,
					test.input,
					`len(Sprint("text"))`,
					options,
				)
				if len(result.ImportChanges) != 0 ||
					!strings.Contains(string(result.Bytes), `import . "`) {
					t.Fatalf(
						"Coordinate() dot import result = %#v, bytes %q",
						result,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinateRejectsOnlyTheUntypedFixThatMayRemoveADotImportUse(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() int {
	Println("kept")
	return len(Sprint("text")) + len("other")
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-use",
				"rewrite",
				"safe",
				edit(input, `len(Sprint("text"))`, "4"),
			),
			selection(
				file,
				"fold-length",
				"rewrite",
				"safe",
				edit(input, `len("other")`, "5"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 ||
		result.Applied[0].RuleID != "fold-length" ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].RuleID != "remove-use" ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(
			result.Rejected[0].Message,
			`cannot prove whether dot import "fmt" is still used`,
		) ||
		!strings.Contains(string(result.Bytes), `len(Sprint("text")) + 5`) {
		t.Fatalf(
			"Coordinate() untyped dot import result = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}
