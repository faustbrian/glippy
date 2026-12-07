package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const assertionFixtureModule = `module example.com/assertions

go 1.25.0

require (
	example.com/testkit v1.0.0
	github.com/frankban/quicktest v1.0.0
	github.com/matryer/is v1.0.0
	github.com/onsi/gomega v1.0.0
	github.com/stretchr/testify v1.0.0
	github.com/stretchr/testify/v2 v2.0.0
	gopkg.in/check.v1 v1.0.0
	gotest.tools/v3 v3.0.0
)

replace github.com/stretchr/testify => ./testify

replace github.com/onsi/gomega => ./gomega

replace gopkg.in/check.v1 => ./check

replace github.com/matryer/is => ./is

replace github.com/stretchr/testify/v2 => ./testifyv2

replace gotest.tools/v3 => ./gotesttools

replace github.com/frankban/quicktest => ./quicktest

replace example.com/testkit => ./testkit
`

// runAssertionRules lints a fixture module whose test files may import stub
// assertion library packages, with tests loaded, and returns diagnostics
// by file base name.
func runAssertionRules(
	t *testing.T,
	ruleID string,
	files map[string]string,
	options map[string]rules.OptionSet,
) map[string][]rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), assertionFixtureModule)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "assert", "assert.go"),
		"package assert\n\nfunc Equal(t any, want, got any) bool { return want == got }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "require", "require.go"),
		"package require\n\nfunc NoError(t any, err error) {}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "gomega", "go.mod"),
		"module github.com/onsi/gomega\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "gomega", "gomega.go"),
		"package gomega\n\nfunc Expect(any) {}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "gomega", "gstruct", "gstruct.go"),
		"package gstruct\n\nfunc Fields() {}\n",
	)
	stubs := []struct {
		dir, module, pkgDir, pkg string
	}{
		{"testify", "", "suite", "suite"},
		{"testifyv2", "github.com/stretchr/testify/v2", "assert", "assert"},
		{"gotesttools", "gotest.tools/v3", "assert", "assert"},
		{"quicktest", "github.com/frankban/quicktest", "", "quicktest"},
		{"testkit", "example.com/testkit", "check", "check"},
	}
	for _, stub := range stubs {
		if stub.module != "" {
			writeFixture(
				t,
				filepath.Join(root, stub.dir, "go.mod"),
				"module " + stub.module + "\n\ngo 1.25.0\n",
			)
		}
		writeFixture(
			t,
			filepath.Join(root, stub.dir, stub.pkgDir, stub.pkg + ".go"),
			"package " + stub.pkg + "\n\nfunc Use() {}\n",
		)
	}
	writeFixture(
		t,
		filepath.Join(root, "check", "go.mod"),
		"module gopkg.in/check.v1\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "check", "check.go"),
		"package check\n\nfunc TestingT(t any) {}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "is", "go.mod"),
		"module github.com/matryer/is\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "is", "is.go"), "package is\n\nfunc New(t any) {}\n")
	writeFixture(
		t,
		filepath.Join(root, "local", "assert", "assert.go"),
		"package assert\n\nfunc Equal(want, got int) bool { return want == got }\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: options,
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%s load = diagnostics %#v, source problems %#v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	byFile := map[string][]rules.Diagnostic{}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID {
				t.Fatalf("unexpected diagnostic %#v", diagnostic)
			}
			name := filepath.Base(file.Path)
			byFile[name] = append(byFile[name], diagnostic)
		}
	}
	return byFile
}

func reportedTexts(
	t *testing.T,
	files map[string]string,
	diagnostics map[string][]rules.Diagnostic,
) map[string][]string {
	t.Helper()
	texts := map[string][]string{}
	for name, list := range diagnostics {
		for _, diagnostic := range list {
			texts[name] = append(
				texts[name],
				files[name][diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
	return texts
}

const assertionLibraryProduction = `package sample

import _ "github.com/stretchr/testify/assert"

func Add(a, b int) int { return a + b }
`

const assertionLibraryInternalTest = `package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
	must "github.com/stretchr/testify/require"
	local "example.com/assertions/local/assert"
)

func TestAdd(t *testing.T) {
	assert.Equal(t, 2, Add(1, 1))
	must.NoError(t, nil)
	_ = local.Equal
}
`

const assertionLibraryExternalTest = `package sample_test

import (
	"testing"

	"github.com/matryer/is"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
	check "gopkg.in/check.v1"
)

func TestExternal(t *testing.T) {
	Expect(1)
	gstruct.Fields()
	check.TestingT(t)
	is.New(t)
}
`

const assertionLibraryMoreTest = `package sample

import (
	"testing"

	_ "github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	assertv2 "github.com/stretchr/testify/v2/assert"
	gotest "gotest.tools/v3/assert"
	"github.com/frankban/quicktest"
)

func TestMore(t *testing.T) {
	suite.Use()
	assertv2.Use()
	gotest.Use()
	quicktest.Use()
}
`

func TestAssertionLibraryImportReportsTestImports(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": assertionLibraryProduction,
		"sample_internal_test.go": assertionLibraryInternalTest,
		"sample_external_test.go": assertionLibraryExternalTest,
		"more_test.go": assertionLibraryMoreTest,
	}
	diagnostics := runAssertionRules(t, "assertion-library-import", files, nil)
	got := reportedTexts(t, files, diagnostics)
	want := map[string][]string{
		"sample_internal_test.go": {
			`"github.com/stretchr/testify/assert"`,
			`must "github.com/stretchr/testify/require"`,
		},
		"sample_external_test.go": {
			`"github.com/matryer/is"`,
			`. "github.com/onsi/gomega"`,
			`"github.com/onsi/gomega/gstruct"`,
			`check "gopkg.in/check.v1"`,
		},
		"more_test.go": {
			`_ "github.com/stretchr/testify/assert"`,
			`"github.com/stretchr/testify/suite"`,
			`assertv2 "github.com/stretchr/testify/v2/assert"`,
			`gotest "gotest.tools/v3/assert"`,
			`"github.com/frankban/quicktest"`,
		},
	}
	assertTextsEqual(t, got, want)
	first := diagnostics["sample_internal_test.go"][0]
	if first.MessageKey != "assertion-library-import" ||
		first.Message !=
			`test imports the assertion library "github.com/stretchr/testify/assert"` ||
		first.Help !=
			"compare with == or cmp.Diff and report with t.Errorf, naming the input, the result and the expected value" ||
		len(first.Fixes) != 0 {
		t.Fatalf("assertion-library-import diagnostic = %#v", first)
	}
}

func TestAssertionLibraryImportHonorsConfiguredLibraries(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": "package sample\n\nfunc Add(a, b int) int { return a + b }\n",
		"sample_test.go": `package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
	local "example.com/assertions/local/assert"
)

func TestAdd(t *testing.T) {
	_ = assert.Equal
	_ = local.Equal
}
`,
	}
	diagnostics := runAssertionRules(
		t,
		"assertion-library-import",
		files,
		map[string]rules.OptionSet{
			"assertion-library-import": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"libraries": rules.StringsOption(
						[]string{"example.com/assertions/local"},
					),
				},
			),
		},
	)
	assertTextsEqual(
		t,
		reportedTexts(t, files, diagnostics),
		map[string][]string{
			"sample_test.go": {`local "example.com/assertions/local/assert"`},
		},
	)
}

func TestAssertionLibraryImportTrimsConfiguredRoots(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": "package sample\n\nfunc Add(a, b int) int { return a + b }\n",
		"sample_test.go": `package sample

import (
	"testing"

	"example.com/testkit/check"
	"github.com/stretchr/testify/assert"
)

func TestAdd(t *testing.T) {
	check.Use()
	_ = assert.Equal
}
`,
	}
	diagnostics := runAssertionRules(
		t,
		"assertion-library-import",
		files,
		map[string]rules.OptionSet{
			"assertion-library-import": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"libraries": rules.StringsOption(
						[]string{"example.com/testkit/", ""},
					),
				},
			),
		},
	)
	assertTextsEqual(
		t,
		reportedTexts(t, files, diagnostics),
		map[string][]string{"sample_test.go": {`"example.com/testkit/check"`}},
	)
}

const deepEqualProduction = `package sample

import "reflect"

func Same(a, b []int) bool { return reflect.DeepEqual(a, b) }
`

const deepEqualTest = `package sample

import (
	"reflect"
	refl "reflect"
	"testing"
)

type fake struct{}

func (fake) DeepEqual(a, b any) bool { return true }

func TestSame(t *testing.T) {
	if !reflect.DeepEqual([]int{1}, []int{1}) {
		t.Fatal("different")
	}
	if !refl.DeepEqual(map[string]int{}, map[string]int{}) {
		t.Fatal("different")
	}
	equal := reflect.DeepEqual
	_ = equal
	_ = reflect.ValueOf(1)
	var f fake
	_ = f.DeepEqual(1, 1)
}
`

func TestReflectDeepEqualInTestReportsTestCalls(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": deepEqualProduction,
		"sample_test.go": deepEqualTest,
	}
	diagnostics := runAssertionRules(t, "reflect-deep-equal-in-test", files, nil)
	assertTextsEqual(
		t,
		reportedTexts(t, files, diagnostics),
		map[string][]string{
			"sample_test.go": {
				"reflect.DeepEqual([]int{1}, []int{1})",
				"refl.DeepEqual(map[string]int{}, map[string]int{})",
			},
		},
	)
	first := diagnostics["sample_test.go"][0]
	if first.MessageKey != "reflect-deep-equal-in-test" ||
		first.Message != "test compares with reflect.DeepEqual" ||
		first.Help !=
			"use cmp.Diff to show what differs, or slices.Equal or maps.Equal for slices and maps of comparable values" ||
		len(first.Fixes) != 0 {
		t.Fatalf("reflect-deep-equal-in-test diagnostic = %#v", first)
	}
}

func TestTestAssertionRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	imports := rules.NewAssertionLibraryImportRule().(rules.TypesRule)
	if _, err := imports.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("assertion-library-import accepted a missing context")
	}
	deepEqual := rules.NewReflectDeepEqualInTestRule().(rules.TypesRule)
	if _, err := deepEqual.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("reflect-deep-equal-in-test accepted a missing context")
	}
}

func assertTextsEqual(t *testing.T, got, want map[string][]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("reported = %#v, want %#v", got, want)
	}
	for name, texts := range want {
		if strings.Join(got[name], "\n") != strings.Join(texts, "\n") {
			t.Fatalf("%s reported = %#v, want %#v", name, got[name], texts)
		}
	}
}
