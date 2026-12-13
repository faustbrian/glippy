package parity

import (
	"bytes"
	"os"
	"context"
	"fmt"
	"maps"
	"slices"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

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
	text, dropped := stubContractText(t, root, paths, intentionallyUnmapped)
	if len(dropped) > 0 {
		t.Fatalf(
			"model entries the stub contracts would drop; map them or list them as intentionally unmapped:\n%s",
			strings.Join(dropped, "\n"),
		)
	}
	// A silently empty mapping would score the fixtures without models.
	for _, required := range
		[]string{
			"stubs/github.com/stretchr/testify/require.NoError",
			"stubs/go.uber.org/zap.Logger.Fatal",
		} {
		if !strings.Contains(text, "symbol = \"" + required + "\"") {
			t.Fatalf("stub contracts lack %s", required)
		}
	}
	fields, err := os.ReadFile(filepath.Join("testdata", "fields.toml"))
	if err != nil {
		t.Fatal(err)
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{Path: "stubs.toml", Bytes: []byte(text)},
			{Path: "fields.toml", Bytes: fields},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// stubContractText maps the model files at paths to stub contracts on the
// fixtures' stubs/ paths, and lists the entries it would drop.
func stubContractText(
	t *testing.T,
	root string,
	paths []string,
	unmapped map[string]string,
) (string, []string) {
	t.Helper()
	var builder strings.Builder
	builder.WriteString("version = 1\n")
	// kept counts the entries of each model symbol the line mapping
	// carried over.
	kept := map[string]int{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var entry strings.Builder
		keep := false
		symbol := ""
		flush := func() {
			if keep {
				builder.WriteString(entry.String())
				kept[symbol]++
			}
			entry.Reset()
			keep = false
			symbol = ""
		}
		inFunction := false
		// A file-level writes-nothing applies to each of its entries.
		writesNothing := false
		inEntry := false
		for _, line := range strings.Split(string(content), "\n") {
			switch {
			case strings.HasPrefix(line, "[["):
				flush()
				inEntry = true
				inFunction = line == "[[functions]]"
				if inFunction {
					entry.WriteString("[[functions]]\n")
					if writesNothing {
						entry.WriteString("writes-nothing = true\n")
					}
				}
			case !inEntry:
				writesNothing = writesNothing || line == "writes-nothing = true"
			case !inFunction:
			case strings.HasPrefix(line, "symbol = \""):
				symbol = strings.TrimSuffix(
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
	return builder.String(), droppedEntries(t, root, paths, kept, unmapped)
}

// droppedEntries lists the model entries for a stub package the fixtures
// have that the line mapping did not carry over and that are not listed as
// intentionally unmapped, plus each listed symbol that is not such an
// entry (DEVELOP-7143). It reads the files as TOML, as the model loader
// does, so an entry the line mapping cannot recognize, such as one with a
// trailing comment or in an inline array, still counts.
func droppedEntries(
	t *testing.T,
	root string,
	paths []string,
	kept map[string]int,
	unmapped map[string]string,
) []string {
	t.Helper()
	type entry struct {
		Symbol string `toml:"symbol"`
	}
	var dropped []string
	listed := map[string]bool{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Functions []entry `toml:"functions"`
			Globals []entry `toml:"globals"`
		}
		if err := toml.Unmarshal(content, &decoded); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		check := func(kind string, symbol string, mapped bool) {
			if mapped || !stubPackageExists(root, "stubs/" + symbol) {
				return
			}
			if _, intended := unmapped[symbol]; intended {
				listed[symbol] = true
				return
			}
			dropped = append(dropped, fmt.Sprintf("%s: %s %s", path, kind, symbol))
		}
		for _, function := range decoded.Functions {
			mapped := kept[function.Symbol] > 0
			if mapped {
				kept[function.Symbol]--
			}
			check("function", function.Symbol, mapped)
		}
		for _, global := range decoded.Globals {
			// Project contracts cannot declare package variables.
			check("global", global.Symbol, false)
		}
	}
	for _, symbol := range slices.Sorted(maps.Keys(unmapped)) {
		if !listed[symbol] {
			dropped = append(
				dropped,
				"intentionally unmapped " +
					symbol +
					" is not an unmapped model entry",
			)
		}
	}
	return dropped
}

// intentionallyUnmapped lists model entries, by symbol, whose stub package
// the fixtures have but that deliberately map to no stub contract, with the
// reason. Project contracts cannot declare package variables, so a
// [[globals]] entry for a stub package belongs here, and so does a function
// the stub package does not declare.
var intentionallyUnmapped = func() map[string]string {
	const absent = "the stub package does not declare it, so no fixture calls it"
	return map[string]string{
		"gotest.tools/assert.Assert": absent,
		"gotest.tools/assert.Check": absent,
		"gotest.tools/assert.ErrorContains": absent,
		"gotest.tools/v3/assert.Check": absent,
		"github.com/stretchr/testify/assert.EqualErrorf": absent,
		"github.com/stretchr/testify/assert.ErrorContainsf": absent,
		"github.com/stretchr/testify/assert.Assertions.EqualError": absent,
		"github.com/stretchr/testify/assert.Assertions.ErrorContains": absent,
		"github.com/stretchr/testify/assert.Assertions.ErrorContainsf": absent,
		"github.com/stretchr/testify/require.Assertions.NotEmpty": absent,
		"github.com/stretchr/testify/require.Assertions.NotEmptyf": absent,
		"github.com/stretchr/testify/require.Assertions.EqualError": absent,
		"github.com/stretchr/testify/require.Assertions.EqualErrorf": absent,
		"github.com/stretchr/testify/require.Assertions.ErrorContains": absent,
	}
}()

// stubPackageExists reports whether the fixtures have the stub package a
// model symbol names.
func stubPackageExists(root, symbol string) bool {
	_, found := stubPackageDirectory(root, symbol)
	return found
}

// stubPackageDirectory returns the fixture directory of the stub package a
// symbol names. The longest package name that names a directory wins, so a
// package name with a dot, as gopkg.in/yaml.v3, is not cut at its first
// dot.
func stubPackageDirectory(root, symbol string) (string, bool) {
	slash := strings.LastIndex(symbol, "/")
	if slash < 0 {
		return "", false
	}
	last := symbol[slash + 1:]
	for dot := strings.LastIndex(last, "."); dot > 0; dot = strings.LastIndex(last[:dot], ".") {
		directory := filepath.Join(root, filepath.FromSlash(symbol[:slash + 1 + dot]))
		if info, err := os.Stat(directory); err == nil && info.IsDir() {
			return directory, true
		}
	}
	return "", false
}

// stubSymbolExists reports whether the fixtures' stub package holds the
// function or method a model symbol names, as package.Func or
// package.Type.Method.
func stubSymbolExists(root, symbol string) bool {
	directory, found := stubPackageDirectory(root, symbol)
	if !found {
		return false
	}
	relative, err := filepath.Rel(root, directory)
	if err != nil {
		return false
	}
	name := strings.TrimPrefix(symbol, filepath.ToSlash(relative) + ".")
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

// TestStubContractsReportDroppedEntries checks that a model entry the stub
// mapping cannot carry fails rather than vanishing, and that a stale
// intentionally unmapped symbol fails too (DEVELOP-7143).
func TestStubContractsReportDroppedEntries(t *testing.T) {
	root := t.TempDir()
	stub := filepath.Join(root, "stubs", "example.com", "lib.v2")
	if err := os.MkdirAll(stub, 0o755); err != nil {
		t.Fatal(err)
	}
	source := "package lib\n\nvar Out *int\n\ntype T struct{}\n\n" +
		"func Read() *int { return nil }\n\nfunc (T) Get() *int { return nil }\n"
	if err := os.WriteFile(filepath.Join(stub, "lib.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(t.TempDir(), "model.toml")
	content := `schema = 1

[[functions]]
symbol = "example.com/lib.v2.Read"
nil-results = [{ result = 0, state = "non-nil" }]

[[functions]]
symbol = "example.com/lib.v2.T.Get"
nil-results = [{ result = 0, state = "non-nil" }]

[[functions]]
symbol = "example.com/lib.v2.Read" # a trailing comment
noreturn = true

[[functions]]
symbol = "example.com/lib.v2.Missing"
noreturn = true

[[functions]]
symbol = "example.com/lib.v2.Listed"
noreturn = true

[[globals]]
symbol = "example.com/lib.v2.Out"
state = "non-nil"

[[globals]]
symbol = "example.com/other.Out"
state = "non-nil"
`
	if err := os.WriteFile(model, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	text, dropped := stubContractText(
		t,
		root,
		[]string{model},
		map[string]string{
			"example.com/lib.v2.Listed": "test",
			"example.com/lib.v2.Gone": "test",
		},
	)
	for _, want := range
		[]string{
			`symbol = "stubs/example.com/lib.v2.Read"`,
			`symbol = "stubs/example.com/lib.v2.T.Get"`,
		} {
		if !strings.Contains(text, want) {
			t.Errorf("stub text lacks %s:\n%s", want, text)
		}
	}
	var got []string
	for _, line := range dropped {
		_, after, found := strings.Cut(line, model + ": ")
		if !found {
			after = line
		}
		got = append(got, after)
	}
	want := []string{
		"function example.com/lib.v2.Read",
		"function example.com/lib.v2.Missing",
		"global example.com/lib.v2.Out",
		"intentionally unmapped example.com/lib.v2.Gone is not an unmapped model entry",
	}
	if !slices.Equal(got, want) {
		t.Errorf("dropped = %q, want %q", got, want)
	}
}
