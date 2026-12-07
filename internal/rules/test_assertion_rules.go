package rules

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	assertionLibraryImportID = "assertion-library-import"
	reflectDeepEqualInTestID = "reflect-deep-equal-in-test"
)

// assertionLibraryDefaults lists the import paths assertion-library-import
// reports by default; a configured path also matches its subpackages.
var assertionLibraryDefaults = []string{
	"github.com/stretchr/testify/assert",
	"github.com/stretchr/testify/require",
	"github.com/stretchr/testify/suite",
	"github.com/stretchr/testify/v2/assert",
	"github.com/onsi/gomega",
	"gopkg.in/check.v1",
	"github.com/matryer/is",
	"gotest.tools/v3/assert",
	"github.com/frankban/quicktest",
}

type assertionLibraryImportRule struct{}

// NewAssertionLibraryImportRule constructs the restriction rule for test files
// that import an assertion library.
func NewAssertionLibraryImportRule() Rule {
	return assertionLibraryImportRule{}
}

func (assertionLibraryImportRule) Metadata() Metadata {
	librariesDefault := StringsOption(append([]string(nil), assertionLibraryDefaults...))
	return Metadata{
		ID: assertionLibraryImportID,
		Summary: "forbids assertion library imports in test files",
		Documentation: "The Google Go Style Guide asks tests to compare with plain Go and cmp, and to report failures with t.Errorf naming the input, the result and the expected value, instead of using an assertion library: such libraries stop at the first failure or print generic messages, and each brings its own vocabulary to learn. The Uber guide uses testify in its own examples, so the sources disagree, and this is an opt-in restriction rule for a codebase that chooses Google's position. It reports an import, in a file whose base name ends in _test.go, of a path in the libraries option or below one; by default testify's assert, require and suite packages and its v2 assert, gomega, gocheck, is, gotest.tools assert and quicktest. The policy rule architecture/import-boundary cannot express this because it never analyzes test files.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: "libraries",
				Summary: "import paths of assertion libraries; an import of a listed path or of a package below it is reported",
				Kind: OptionStrings,
				Default: &librariesDefault,
			},
		},
		KnownLimitations: []string{
			"The default list is a starting point covering widely used libraries; a codebase that uses another one adds its path to the libraries option.",
			"Only files whose base name ends in _test.go are checked; a test helper package that wraps an assertion library is not reported.",
			"Imports are matched by path, so a fork or a vendored copy under another path is reported only when its path is configured.",
			"No fix is offered because rewriting assertions changes how failures are reported.",
		},
		Examples: []Example{
			{
				Title: "Compare in plain Go",
				Incorrect: "import \"github.com/stretchr/testify/assert\"\n\nassert.Equal(t, want, got)",
				Correct: "if got != want {\n\tt.Errorf(\"Add(1, 1) = %d, want %d\", got, want)\n}",
			},
		},
	}
}

func (assertionLibraryImportRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			assertionLibraryImportID,
		)
	}
	if !strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	// The option has a default, and type-checked files have valid import
	// paths, so neither lookup can fail.
	libraries, _ := ctx.StringsOption("libraries")
	var findings []Finding
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if !importBelowAny(path, libraries) {
			continue
		}
		range_, err := ctx.Range(spec)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: assertionLibraryImportID,
				Message: fmt.Sprintf(
					"test imports the assertion library %s",
					strconv.Quote(path),
				),
				Range: range_,
				Help: "compare with == or cmp.Diff and report with t.Errorf, naming the input, the result and the expected value",
			},
		)
	}
	return findings, nil
}

// importBelowAny reports whether path is one of roots or a package below one.
// A trailing slash on a root is ignored, and an empty root matches nothing.
func importBelowAny(path string, roots []string) bool {
	for _, root := range roots {
		root = strings.TrimSuffix(root, "/")
		if root == "" {
			continue
		}
		if path == root || strings.HasPrefix(path, root + "/") {
			return true
		}
	}
	return false
}

type reflectDeepEqualInTestRule struct{}

// NewReflectDeepEqualInTestRule constructs the restriction rule for
// reflect.DeepEqual calls in test files.
func NewReflectDeepEqualInTestRule() Rule {
	return reflectDeepEqualInTestRule{}
}

func (reflectDeepEqualInTestRule) Metadata() Metadata {
	return Metadata{
		ID: reflectDeepEqualInTestID,
		Summary: "forbids reflect.DeepEqual calls in test files",
		Documentation: "reflect.DeepEqual answers only whether two values are equal, so a failing test cannot say what differs, and it compares unexported fields and treats a nil slice and an empty one as different, which makes tests depend on representation. The Google Go Style Guide asks tests to use cmp.Equal and cmp.Diff instead; since Go 1.21 slices.Equal and maps.Equal cover slices and maps of comparable values without a dependency. Other guides accept reflect.DeepEqual, so this is an opt-in restriction rule. It reports a call of reflect.DeepEqual in a file whose base name ends in _test.go. The policy rule api/forbidden-call cannot express this because it never analyzes test files.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only direct calls are reported; reflect.DeepEqual used as a function value is not.",
			"Production code is not checked, where reflect.DeepEqual can be the right tool.",
			"No fix is offered because cmp.Diff is a new dependency and its options depend on the compared types.",
		},
		Examples: []Example{
			{
				Title: "Show the difference",
				Incorrect: "if !reflect.DeepEqual(got, want) {\n\tt.Errorf(\"got %v, want %v\", got, want)\n}",
				Correct: "if diff := cmp.Diff(want, got); diff != \"\" {\n\tt.Errorf(\"mismatch (-want +got):\\n%s\", diff)\n}",
			},
		},
	}
}

func (reflectDeepEqualInTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			reflectDeepEqualInTestID,
		)
	}
	if !strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") ||
		!exactPackageFunction(
			restrictionCallObject(ctx.Info(), call),
			"reflect",
			"DeepEqual",
		) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: reflectDeepEqualInTestID,
			Message: "test compares with reflect.DeepEqual",
			Range: range_,
			Help: "use cmp.Diff to show what differs, or slices.Equal or maps.Equal for slices and maps of comparable values",
		},
	}, nil
}
