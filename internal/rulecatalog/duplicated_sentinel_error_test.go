package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestDuplicatedSentinelErrorReportsRecreatedSentinels(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	stderrors "errors"
)

var defaults = []error{errors.New("busy")}

var ErrNotFound = errors.New("not found")

var (
	errClosed = errors.New("closed")
	errBusy, errFull = errors.New("busy"), errors.New("full")
)

const closedText = "closed"

func find(ok bool) error {
	if !ok {
		return errors.New("not found")
	}
	retry := func() error { return stderrors.New(closedText) }
	_ = retry
	return errors.New("full")
}
`
	result := runOnePedanticRule(t, "duplicated-sentinel-error", input)
	want := []string{
		`errors.New("busy")`,
		`errors.New("not found")`,
		`stderrors.New(closedText)`,
		`errors.New("full")`,
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("duplicated-sentinel-error result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if got := input[diagnostic.Range.Start:diagnostic.Range.End];
			got != want[index] || diagnostic.MessageKey != "duplicated-sentinel-error" {
			t.Fatalf(
				"duplicated-sentinel-error range[%d] = %q, want %q",
				index,
				got,
				want[index],
			)
		}
	}
	messages := []struct {
		text, name string
	}{
		{"busy", "errBusy"},
		{"not found", "ErrNotFound"},
		{"closed", "errClosed"},
		{"full", "errFull"},
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := messages[index]
		if diagnostic.Message !=
			"errors.New(\"" +
				expected.text +
				"\") recreates sentinel " +
				expected.name +
				", so errors.Is(err, " +
				expected.name +
				") does not match it" ||
			diagnostic.Help !=
				"return " +
					expected.name +
					", or wrap it with fmt.Errorf and %w to add context" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"duplicated-sentinel-error diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDuplicatedSentinelErrorIgnoresDistinctErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

type local struct{}

func (local) New(text string) error { return nil }

var errors2 local

var ErrNotFound = errors.New("not found")

var ErrMissing = errors.New("not found")

var _ = errors.New("ignored")

func run(text string) error {
	_ = errors.New("ignored")
	_ = errors.New("Not Found")
	_ = errors.New(text)
	_ = fmt.Errorf("not found")
	_ = errors2.New("not found")
	return fmt.Errorf("lookup: %w", ErrNotFound)
}
`
	result := runOnePedanticRule(t, "duplicated-sentinel-error", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf(
			"duplicated-sentinel-error negative result = %#v",
			result.Files[0].Diagnostics,
		)
	}
}

func TestDuplicatedSentinelErrorComparesAcrossPackageFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sentinelfiles\n\ngo 1.25.0\n",
	)
	files := map[string]string{
		"errs.go": "package sample\n\nimport \"errors\"\n\nvar ErrGone = errors.New(\"gone\")\n",
		"use.go": "package sample\n\nimport . \"errors\"\n\nfunc use() error { return New(\"gone\") }\n",
		"use_test.go": "package sample\n\nimport \"errors\"\n\nfunc check() error { return errors.New(\"gone\") }\n",
		"ext_test.go": "package sample_test\n\nimport \"errors\"\n\nfunc external() error { return errors.New(\"gone\") }\n",
	}
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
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
				"duplicated-sentinel-error": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]int{}
	for _, file := range result.Files {
		reported[filepath.Base(file.Path)] += len(file.Diagnostics)
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.Message !=
				`errors.New("gone") recreates sentinel ErrGone, so errors.Is(err, ErrGone) does not match it` {
				t.Fatalf(
					"duplicated-sentinel-error cross-file diagnostic = %#v",
					diagnostic,
				)
			}
		}
	}
	want := map[string]int{"errs.go": 0, "use.go": 1, "use_test.go": 1, "ext_test.go": 0}
	if !reflect.DeepEqual(reported, want) {
		t.Fatalf(
			"duplicated-sentinel-error cross-file result = %#v, want %#v",
			reported,
			want,
		)
	}
}

func TestDuplicatedSentinelErrorKeepsTestSentinelsInTests(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sentinels\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"errors\"\n\nfunc run() error { return errors.New(\"fixture\") }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"//line sample.go:1\npackage sample\n\nimport \"errors\"\n\nvar errFixture = errors.New(\"fixture\")\n\nfunc check() error { return errors.New(\"fixture\") }\n",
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
				"duplicated-sentinel-error": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]int{}
	for _, file := range result.Files {
		reported[filepath.Base(file.Path)] += len(file.Diagnostics)
	}
	if reported["sample.go"] != 0 || reported["sample_test.go"] != 1 {
		t.Fatalf("duplicated-sentinel-error test sentinel result = %#v", reported)
	}
}

func TestDuplicatedSentinelErrorHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/duplicatedsentinel\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "errors"

var errGone = errors.New("gone")

func suppressed() error {
	//glippy:ignore duplicated-sentinel-error -- callers compare this message text by contract
	return errors.New("gone")
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "errors"

var errGonegenerated = errors.New("gone")

func generated() error { return errors.New("gone") }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "errors"

var errGoneinvalid = errors.New("gone")

func invalid() error { return errors.New("gone") }

var broken string = 1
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
				"duplicated-sentinel-error": rules.SeverityError,
			},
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
		t.Fatalf("duplicated-sentinel-error policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"duplicated-sentinel-error" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed duplicated-sentinel-error result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded duplicated-sentinel-error result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestDuplicatedSentinelErrorMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"duplicated-sentinel-error": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 duplicated-sentinel-error selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("duplicated-sentinel-error")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySuspicious, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("duplicated-sentinel-error metadata = %#v, found = %v", metadata, found)
	}
}

func TestDuplicatedSentinelErrorRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewDuplicatedSentinelErrorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	withoutFile := rules.NewTypesContext(
		nil,
		nil,
		token.NewFileSet(),
		"",
		nil,
		&types.Info{},
		false,
		rules.OptionSet{},
		nil,
	)
	if findings, err := rule.RunTypes(withoutFile, &ast.CallExpr{});
		err == nil || findings != nil {
		t.Fatalf("RunTypes(no file) = %#v, %v", findings, err)
	}
}

func BenchmarkDuplicatedSentinelErrorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"duplicated-sentinel-error",
		"package sample\nimport \"errors\"\nvar errGone = errors.New(\"gone\")\nfunc run() error { return errors.New(\"gone\") }\n",
	)
}
