package parity

import (
	"bytes"
	"os"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

// nilabilityFindings runs glippy's nil-safety rules over the fixtures, which
// are laid out as a GOPATH, and returns their findings with paths relative
// to the fixture root.
func nilabilityFindings(t *testing.T) []Finding {
	t.Helper()
	options := fixtureLoadOptions(t)
	root, overlay := options.Dir, options.Overlay
	loaded, err := analysis.LoadPackages(context.Background(), options)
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
			// Offsets are into the source glippy loaded, so a patched
			// file's lines are counted in its patched content.
			if patched, isPatched := overlay[filepath.Join(
				root,
				filepath.FromSlash(file),
			)];
				isPatched {
				content = patched
			} else if content, err = os.ReadFile(filepath.Join(root, file));
				err != nil {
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
	"slice of nil slice with a bound that may be positive": nilability.SliceIndex,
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

// stubContracts declares the library models for the fixtures' stub
// packages. NilAway's fixtures import libraries such as testify from
// stubs/<import path> in a GOPATH, outside any module, so the models, which
// apply by module and version, never match them. The same entries, renamed
// to the stub paths and given as project contracts, stand in for them.
// Entries whose stub package or symbol the fixtures lack are left out.
func stubContracts(t *testing.T, root string) contracts.Set {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "models", "data", "*.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var builder strings.Builder
	builder.WriteString("version = 1\n")
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var entry strings.Builder
		keep := false
		flush := func() {
			if keep {
				builder.WriteString(entry.String())
			}
			entry.Reset()
			keep = false
		}
		inFunction := false
		// A file-level writes-nothing applies to each of its entries.
		writesNothing := false
		for _, line := range strings.Split(string(content), "\n") {
			switch {
			case strings.HasPrefix(line, "[["):
				flush()
				inFunction = line == "[[functions]]"
				if inFunction {
					entry.WriteString("[[functions]]\n")
					if writesNothing {
						entry.WriteString("writes-nothing = true\n")
					}
				}
			case !inFunction:
				writesNothing = writesNothing || line == "writes-nothing = true"
			case strings.HasPrefix(line, "symbol = \""):
				symbol := strings.TrimSuffix(
					strings.TrimPrefix(line, "symbol = \""),
					"\"",
				)
				stub := "stubs/" + symbol
				keep = stubSymbolExists(root, stub)
				entry.WriteString("symbol = \"" + stub + "\"\n")
			case strings.HasPrefix(line, "#"), strings.TrimSpace(line) == "":
			default:
				// A condition's when names a symbol, renamed like the entry's.
				entry.WriteString(
					strings.ReplaceAll(line, `when = "`, `when = "stubs/`) +
						"\n",
				)
			}
		}
		flush()
	}
	// A silently empty mapping would score the fixtures without models.
	for _, required := range
		[]string{
			"stubs/github.com/stretchr/testify/require.NoError",
			"stubs/go.uber.org/zap.Logger.Fatal",
		} {
		if !strings.Contains(builder.String(), "symbol = \"" + required + "\"") {
			t.Fatalf("stub contracts lack %s", required)
		}
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{{Path: "stubs.toml", Bytes: []byte(builder.String())}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// stubSymbolExists reports whether the fixtures' stub package holds the
// function or method a model symbol names, as package.Func or
// package.Type.Method.
func stubSymbolExists(root, symbol string) bool {
	slash := strings.LastIndex(symbol, "/")
	dot := strings.Index(symbol[slash + 1:], ".")
	if slash < 0 || dot < 0 {
		return false
	}
	directory := filepath.Join(root, filepath.FromSlash(symbol[:slash + 1 + dot]))
	name := symbol[slash + 1 + dot + 1:]
	pattern := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(name) + `[\[(]`)
	if receiver, method, isMethod := strings.Cut(name, "."); isMethod {
		pattern = regexp.MustCompile(
			`(?m)^func \([^)]*\b` +
				regexp.QuoteMeta(receiver) +
				`\b[^)]*\) ` +
				regexp.QuoteMeta(method) +
				`[\[(]`,
		)
	}
	files, err := filepath.Glob(filepath.Join(directory, "*.go"))
	if err != nil {
		return false
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err == nil && pattern.Match(content) {
			return true
		}
	}
	return false
}

// fixtureLoadOptions is the one load configuration of the NilAway
// fixtures, shared by the scoreboard and the summaries harness so they
// cannot score the same fixture differently (DEVELOP-7144): the fixtures'
// GOPATH, their patches, and the library models as stub contracts.
func fixtureLoadOptions(t *testing.T) analysis.PackageLoadOptions {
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
	return analysis.PackageLoadOptions{
		Dir: root,
		Patterns: patterns,
		Requirement: rules.RequireSSA,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: analysis.ModuleGOPATH,
		Env: append(os.Environ(), "GOPATH=" + gopath, "GOFLAGS="),
		Contracts: stubContracts(t, root),
		Overlay: fixturePatches(t, root),
	}
}

// fixturePatches reads testdata/patches.txt and returns the load overlay
// that applies each patch to its fixture file. A patch whose old text is
// not on its line fails the test, so a changed fixture cannot silently
// drop one.
func fixturePatches(t *testing.T, root string) map[string][]byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "patches.txt"))
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string][]byte{}
	for number, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		location, replacement, found := strings.Cut(line, " ")
		old, new, arrow := strings.Cut(replacement, " => ")
		file, lineText, colon := strings.Cut(location, ":")
		lineNumber, err := strconv.Atoi(lineText)
		if !found || !arrow || !colon || err != nil || old == "" {
			t.Fatalf(
				"patches.txt line %d: want <file>:<line> <old> => <new>",
				number + 1,
			)
		}
		path := filepath.Join(root, filepath.FromSlash(file))
		source, read := overlay[path]
		if !read {
			if source, err = os.ReadFile(path); err != nil {
				t.Fatal(err)
			}
		}
		lines := strings.Split(string(source), "\n")
		if lineNumber < 1 ||
			lineNumber > len(lines) ||
			!strings.Contains(lines[lineNumber - 1], old) {
			t.Fatalf(
				"patches.txt line %d: %s:%d does not contain %q",
				number + 1,
				file,
				lineNumber,
				old,
			)
		}
		lines[lineNumber - 1] = strings.Replace(lines[lineNumber - 1], old, new, 1)
		overlay[path] = []byte(strings.Join(lines, "\n"))
	}
	return overlay
}
