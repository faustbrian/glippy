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

func TestErrorMessageMatchReportsMessageMatchesInTests(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"strings"
	"testing"
)

type codedError interface {
	error
	Code() int
}

func load() error { return errors.New("not found") }

func TestLoad(t *testing.T) {
	err := load()
	if err == nil || err.Error() != "not found" {
		t.Fatal(err)
	}
	if "not found" == (err).Error() {
		return
	}
	if !strings.Contains(err.Error(), "found") || !(strings.HasPrefix(err.Error(), "not")) {
		return
	}
	if !strings.HasSuffix(err.Error(), "d") || strings.EqualFold(err.Error(), "NOT FOUND") {
		return
	}
	if strings.Contains(err.Error(), "found") == false || err.Error() != load().Error() {
		return
	}
	switch err.Error() {
	case "not found":
	}
	var coded codedError
	if coded != nil && coded.Error() == "x" {
		return
	}
}
`
	result := runErrorMessageMatch(t, input)
	assertRuleRanges(
		t,
		input,
		result,
		"error-message-match",
		"error-message-match",
		[]string{
			"err.Error()",
			"(err).Error()",
			"err.Error()",
			"err.Error()",
			"err.Error()",
			"err.Error()",
			"err.Error()",
			"err.Error()",
			"err.Error()",
			"coded.Error()",
		},
	)
	wantUses := []string{
		"comparing",
		"comparing",
		"strings.Contains on",
		"strings.HasPrefix on",
		"strings.HasSuffix on",
		"strings.EqualFold on",
		"strings.Contains on",
		"comparing",
		"switching on",
		"comparing",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"test identifies an error by " + wantUses[index] + " its message" ||
			diagnostic.Help !=
				"check the error with errors.Is against a sentinel or errors.As against an error type" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("error-message-match diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestErrorMessageMatchIgnoresConcreteTypesAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type parseError struct{ line int }

func (e *parseError) Error() string { return fmt.Sprintf("line %d", e.line) }

type named struct{}

func (named) Error() string { return "named" }

func check[E error](value E) bool { return value.Error() == "x" }

func load() error { return errors.New("not found") }

var errNotFound = errors.New("not found")

func TestShapes(t *testing.T) {
	err := load()
	concrete := &parseError{line: 3}
	if concrete.Error() != "line 3" || (named{}).Error() == "named" {
		t.Fatal("concrete")
	}
	if !errors.Is(err, errNotFound) {
		t.Fatal(err)
	}
	message := err.Error()
	if message == "not found" || len(err.Error()) == 0 || err.Error() < "z" {
		return
	}
	if strings.Index(err.Error(), "x") > 0 || !strings.HasPrefix("x", "y") {
		return
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "x") == true {
		t.Fatal("message leaks the secret")
	}
	if err.Error() == "" {
		t.Fatal("empty message")
	}
	_ = fmt.Sprint(err) == "x"
	_ = check(err)
	switch {
	case err.Error() > "":
	}
}
`
	result := runErrorMessageMatch(t, input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("error-message-match negative result = %#v", result)
	}
}

func TestErrorMessageMatchIgnoresNonTestFiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import "errors"

func Classify(err error) bool { return err != nil && err.Error() == "EOF" }

var _ = errors.New
`
	result := runOnePedanticRule(t, "error-message-match", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("non-test error-message-match result = %#v", result)
	}
}

func runErrorMessageMatch(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/errormessage\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"error-message-match": rules.SeverityWarn,
			},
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
			"error-message-match package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestErrorMessageMatchHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/errormessage\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed_test.go"),
		`package sample

import "testing"

func TestSuppressed(t *testing.T) {
	var err error
	//glippy:ignore error-message-match -- the vendor error has no sentinel or type
	_ = err != nil && err.Error() == "x"
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated_test.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "testing"

func TestGenerated(t *testing.T) {
	var err error
	_ = err != nil && err.Error() == "x"
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid_test.go"),
		`package invalid

import "testing"

func TestInvalid(t *testing.T) {
	var broken string = 1
	_ = broken
	var err error
	_ = err != nil && err.Error() == "x"
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"error-message-match": rules.SeverityError,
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
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("error-message-match policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed_test.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "error-message-match" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed error-message-match result = %#v", file)
			}
		case "generated_test.go", "invalid_test.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded error-message-match result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestErrorMessageMatchMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"error-message-match": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 error-message-match selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("error-message-match")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeBinaryExpr,
				rules.NodeUnaryExpr,
				rules.NodeCallExpr,
				rules.NodeSwitchStmt,
			},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("error-message-match metadata = %#v, found = %v", metadata, found)
	}
}

func TestErrorMessageMatchRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewErrorMessageMatchRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkErrorMessageMatchPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/errormessagebenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample_test.go"),
		"package sample\nimport \"testing\"\nfunc TestRun(t *testing.T) { var err error; _ = err != nil && err.Error() == \"x\" }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"error-message-match": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
		1,
	)
}
