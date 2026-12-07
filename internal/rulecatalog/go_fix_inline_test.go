package rulecatalog_test

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const goFixInlineDependency = `package dep

//go:fix inline
func Old(x int) int { return New(x) }

func New(x int) int { return x + 1 }

//go:fix inline
const OldLimit = NewLimit

const NewLimit = 10

//go:fix inline
type OldName = NewName

type NewName struct{}

func Plain(x int) int { return x }
`

const goFixInlineUse = `package app

import "example.com/inline/dep"

//go:fix inline
func localOld() int { return dep.New(2) }

func Use() int {
	var name dep.OldName
	_ = name
	return dep.Old(1) + dep.OldLimit + localOld() + dep.Plain(3) + dep.New(4)
}
`

func TestGoFixInlineReportsMarkedUsesAcrossPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/inline\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "dep", "dep.go"), goFixInlineDependency)
	writeFixture(t, filepath.Join(root, "app", "app.go"), goFixInlineUse)
	result := runOneRulePackages(t, root, "go-fix-inline")
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf("load = %#v, %#v", result.LoadDiagnostics, result.SourceProblems)
	}
	var got []string
	for _, file := range result.Files {
		if filepath.Base(file.Path) != "app.go" {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
			}
			continue
		}
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.MessageKey != "go-fix-inline" ||
				len(diagnostic.Fixes) != 1 ||
				diagnostic.Fixes[0].Name != "go-fix-inline" ||
				diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
				diagnostic.Help !=
					"https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/inline" {
				t.Fatalf("diagnostic = %#v", diagnostic)
			}
			original := string(content[diagnostic.Range.Start:diagnostic.Range.End])
			fixed := applyRuleEdits(string(content), diagnostic.Fixes[0].Edits)
			replacement := map[string]string{
				"dep.Old(1)": "dep.New(1)",
				"dep.OldLimit": "dep.NewLimit",
				"dep.OldName": "dep.NewName",
				"localOld()": "dep.New(2) + dep.Plain",
			}[original]
			if replacement == "" || !strings.Contains(fixed, replacement) {
				t.Fatalf("fix for %s gave:\n%s", original, fixed)
			}
			got = append(got, original + ": " + diagnostic.Message)
		}
	}
	sort.Strings(got)
	want := []string{
		"dep.Old(1): Call of dep.Old should be inlined",
		"dep.OldLimit: Constant dep.OldLimit should be inlined",
		"dep.OldName: Type alias dep.OldName should be inlined",
		"localOld(): Call of app.localOld should be inlined",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}

func TestGoFixInlineRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("go-fix-inline")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetMigration}) ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "go-fix-inline" {
		t.Fatalf("go-fix-inline metadata = %#v, found = %v", metadata, found)
	}
}

// applyRuleEdits applies non-overlapping edits to content.
func applyRuleEdits(content string, edits []rules.Edit) string {
	sorted := append([]rules.Edit(nil), edits...)
	sort.Slice(
		sorted,
		func(i, j int) bool {
			return sorted[i].Range.Start > sorted[j].Range.Start
		},
	)
	for _, edit := range sorted {
		content = content[:edit.Range.Start] + edit.NewText + content[edit.Range.End:]
	}
	return content
}
