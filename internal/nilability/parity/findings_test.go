package parity

import (
	"bytes"
	"os"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

// nilabilityFindings runs glippy's nil-safety rules over the fixtures, which
// are laid out as a GOPATH, and returns their findings with paths relative
// to the fixture root.
func nilabilityFindings(t *testing.T) []Finding {
	t.Helper()
	gopath, err := filepath.Abs(filepath.Dir(fixtureRoot))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(gopath, "src")
	var patterns []string
	for _, directory := range fixtureDirectories(t) {
		patterns = append(patterns, directory + "/...")
	}
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			ModuleMode: analysis.ModuleGOPATH,
			Env: append(os.Environ(), "GOPATH=" + gopath, "GOFLAGS="),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	ruleset := []rules.Rule{rules.NewNilFlowRule()}
	for _, rule := range rules.DefaultRules() {
		if rule.Metadata().ID == "nilness" {
			ruleset = append(ruleset, rule)
		}
	}
	registry, err := rules.NewRegistry(ruleset...)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
			// NilAway reports plain map reads, and divergence N34 records
			// that nil-flow does so only with map-reads, so parity is
			// scored with it on.
			RuleOptions: map[string]rules.OptionSet{
				"nil-flow": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"map-reads": rules.BooleanOption(true),
					},
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := analysis.RunSSA(context.Background(), loaded, registry, selection)
	if err != nil {
		t.Fatal(err)
	}
	findings := make([]Finding, 0, len(diagnostics))
	contents := map[string][]byte{}
	for _, diagnostic := range diagnostics {
		class, reported := findingClass(t, diagnostic)
		if !reported {
			continue
		}
		file, err := fixturePath(root, diagnostic.Path)
		if err != nil {
			t.Fatal(err)
		}
		content, read := contents[file]
		if !read {
			content, err = os.ReadFile(filepath.Join(root, file))
			if err != nil {
				t.Fatal(err)
			}
			contents[file] = content
		}
		if diagnostic.Range.Start > len(content) {
			t.Fatalf(
				"%s: offset %d is past the end of the file",
				file,
				diagnostic.Range.Start,
			)
		}
		line := 1 + bytes.Count(content[:diagnostic.Range.Start], []byte("\n"))
		findings = append(findings, Finding{File: file, Line: line, Class: class})
	}
	return findings
}

func fixturePath(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return "", err
	}
	if relative == ".." || strings.HasPrefix(relative, ".." + string(filepath.Separator)) {
		return "", fmt.Errorf("finding in %s is outside the fixtures", path)
	}
	return filepath.ToSlash(relative), nil
}

// nilnessClasses maps the messages of nilness's dereferences of values proven
// nil to the class of the operation, since nil-flow leaves those to nilness.
// An empty class is an operation NilAway does not report.
var nilnessClasses = map[string]nilability.Class{
	"nil dereference in field selection": nilability.FieldAccess,
	"nil dereference in map update": nilability.MapWrite,
	"nil dereference in load": nilability.Dereference,
	"nil dereference in store": nilability.Dereference,
	"nil dereference in index operation": nilability.Dereference,
	"nil dereference in array index operation": nilability.Dereference,
	"nil dereference in slice operation": nilability.Dereference,
	"index of nil slice": nilability.SliceIndex,
	"nil dereference in dynamic method call": nilability.MethodCall,
	"nil dereference in dynamic function call": nilability.Dereference,
	"nil dereference in type assertion": "",
	"range of nil slice": "",
	"range over nil map": "",
	"receive from nil channel": "",
	"send to nil channel": "",
}

// findingClass returns the class of a nil-flow or nilness diagnostic and
// whether it is a nil-safety finding at all.
func findingClass(t *testing.T, diagnostic rules.Diagnostic) (nilability.Class, bool) {
	t.Helper()
	if diagnostic.RuleID == "nilness" {
		if diagnostic.MessageKey != "nilderef" {
			return "", false
		}
		class, known := nilnessClasses[diagnostic.Message]
		if !known {
			t.Fatalf(
				"%s: nilness message %q has no class",
				diagnostic.Path,
				diagnostic.Message,
			)
		}
		return class, class != ""
	}
	class, known := rules.NilFlowClass(diagnostic.MessageKey)
	if !known {
		t.Fatalf(
			"%s: message key %q names no class",
			diagnostic.Path,
			diagnostic.MessageKey,
		)
	}
	return class, true
}
