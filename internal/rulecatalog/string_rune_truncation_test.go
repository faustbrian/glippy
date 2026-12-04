package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestStringRuneTruncationReportsByteTruncations(t *testing.T) {
	t.Parallel()

	input := `package sample

const maxName = 40

type label struct{ text string }

func guarded(name string, limit int) string {
	if len(name) > maxName {
		name = name[:maxName]
	}
	if limit < len(name) {
		return name[0:limit] + "..."
	}
	return name
}

func early(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	return name[:limit]
}

func tail(name string) string {
	if len(name) >= 8 && name != "" {
		return name[len(name)-8:]
	}
	return name
}

func field(value label, limit int) string {
	if len(value.text) > limit-3 {
		return value.text[:limit-3]
	}
	return value.text
}

func clamp(name string, limit int) string {
	return name[:min(limit, len(name))] + name[:min(len(name), 10)]
}

func either(name string, limit int) string {
	if len(name) < limit || name == "" {
		return name
	}
	return name[:limit]
}

func inLoop(names []string) {
	for index, name := range names {
		if len(name) <= 16 {
			continue
		}
		names[index] = name[:16]
	}
}

func duplicateGuards(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	if len(name) > limit {
		return name[:limit] + "1"
	}
	return name
}

func nestedLoop(name string, items []int, limit int) {
	if len(name) <= limit {
		return
	}
	for range items {
		if len(name) > limit {
			use(name[:limit] + "2")
		}
	}
}

func use(string) {}

func reversedEarly(name string, limit int) string {
	if limit >= len(name) {
		panic("short")
	}
	return name[:limit] + "3"
}

func asciiTail(value string) string {
	if len(value) > 4 && value[4] == ':' {
		return value[len(value)-4:]
	}
	return value
}

func selectSend(out chan string, message string, done chan struct{}) {
	select {
	case out <- message[:min(len(message), 64)]:
	case <-done:
		if len(message) > 5 {
			use(message[:5])
		}
	}
}

func inSwitch(name string, kind int) string {
	switch kind {
	case 1:
		if len(name) > 4 {
			return name[:4]
		}
	}
	return name
}
`
	result := runOnePedanticRule(t, "string-rune-truncation", input)
	want := [][2]string{
		{"name = name[:maxName]", "name[:maxName]"},
		{"return name[0:limit] + ", "name[0:limit]"},
		{"return name[:limit]\n}\n\nfunc tail", "name[:limit]"},
		{"return name[len(name)-8:]", "name[len(name)-8:]"},
		{"return value.text[:limit-3]", "value.text[:limit-3]"},
		{"return name[:min(limit, len(name))]", "name[:min(limit, len(name))]"},
		{"+ name[:min(len(name), 10)]", "name[:min(len(name), 10)]"},
		{"return name[:limit]\n}\n\nfunc inLoop", "name[:limit]"},
		{"names[index] = name[:16]", "name[:16]"},
		{"return name[:limit] + \"1\"", "name[:limit]"},
		{"use(name[:limit] + \"2\")", "name[:limit]"},
		{"return name[:limit] + \"3\"", "name[:limit]"},
		{"return value[len(value)-4:]", "value[len(value)-4:]"},
		{"case out <- message[:min(len(message), 64)]", "message[:min(len(message), 64)]"},
		{"use(message[:5])", "message[:5]"},
		{"return name[:4]", "name[:4]"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("string-rune-truncation result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		context := strings.Index(input, want[index][0])
		if context < 0 {
			t.Fatalf("missing diagnostic context %q", want[index][0])
		}
		start := context + strings.Index(want[index][0], want[index][1])
		if diagnostic.RuleID != "string-rune-truncation" ||
			diagnostic.MessageKey != "string-rune-truncation" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][1]) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("string-rune-truncation diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	first := diagnostics[0]
	if first.Message !=
		"truncating string name to a byte length can split a multi-byte UTF-8 character" ||
		first.Help !=
			"cut at a rune boundary, for example by moving the cut back while !utf8.RuneStart(s[n]), or count runes if the limit is in characters" {
		t.Fatalf("string-rune-truncation message = %#v", first)
	}
}

func TestStringRuneTruncationIgnoresSafeShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"
	"unicode/utf8"
)

const fixed = "constant text"

func bytesSlice(data []byte, limit int) []byte {
	if len(data) > limit {
		return data[:limit]
	}
	return data
}

func unguarded(name string, limit int) string {
	return name[:limit]
}

func otherBound(name string, limit, other int) string {
	if len(name) > limit {
		return name[:other]
	}
	return name
}

func otherString(name, other string, limit int) string {
	if len(name) > limit {
		return other[:limit]
	}
	return name
}

func shortBranch(name string, limit int) string {
	if len(name) <= limit {
		return name[:limit]
	}
	return name
}

func elseBranch(name string, limit int) string {
	if len(name) > limit {
		return name
	} else {
		return name[:limit]
	}
}

func noReturn(name string, limit int) string {
	if len(name) <= limit {
		name += "!"
	}
	return name[:limit]
}

func repaired(name string, limit int) string {
	if len(name) > limit {
		name = name[:limit]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	return name
}

func repairedAfter(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	cut := name[:limit]
	return strings.ToValidUTF8(cut, "") + string(utf8.RuneError)
}

func index(name string) string {
	if at := strings.IndexByte(name, ':'); at >= 0 && len(name) > at {
		return name[:at]
	}
	return name
}

func zero(name string) string {
	if len(name) > 0 {
		return name[:0]
	}
	return name
}

func constantString() string {
	if len(fixed) > 4 {
		return fixed[:4]
	}
	return fixed
}

func rebound(name string, limit int) string {
	if len(name) > limit {
		limit = 3
		return name[:limit]
	}
	return name
}

func closure(name string, limit int) func() string {
	if len(name) > limit {
		return func() string { return name[:limit] }
	}
	return nil
}

func offset(name string, limit int) string {
	if len(name) > limit {
		return name[1:limit]
	}
	return name
}

func threeIndex(data []byte, limit int) []byte {
	if len(data) > limit {
		return data[:limit:limit]
	}
	return data
}

func minOther(name string, limit, other int) string {
	return name[:min(limit, other)] + name[:min(len(name), len(name))]
}

func call(name string) string {
	if len(name) > size() {
		return name[:size()]
	}
	return name
}

func size() int { return 3 }

func minRepaired(value string) string {
	candidate := value[:min(len(value), 10)]
	if utf8.ValidString(candidate) {
		return candidate
	}
	return ""
}

func comparedOnly(name string) bool {
	if len(name) > 7 && name[:7] == "sha256:" {
		return true
	}
	return strings.EqualFold(name[:min(len(name), 2)], "x-") ||
		name[:min(2, len(name))] != "y-"
}

func repairedAfterIf(name string, limit int) string {
	if len(name) > limit {
		name = name[:limit]
	}
	return strings.ToValidUTF8(name, "")
}

func dispatch(line string) bool {
	if len(line) > 4 {
		switch line[:4] {
		case "GET ", "PUT ":
			return true
		}
	}
	return false
}

func comparedInBody(name string) bool {
	if len(name) > 7 {
		return name[:7] == "sha256:"
	}
	return false
}

func partialRebound(name string, limit int) string {
	if len(name) > limit-3 {
		limit = 10
		return name[:limit-3]
	}
	return name
}

type holder struct{ text string }

func load() holder { return holder{} }

func parentReassigned(value holder, limit int) string {
	if len(value.text) > limit {
		value = load()
		return value.text[:limit]
	}
	return ""
}

func stringReassigned(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	name = strings.Repeat("x", limit+1)
	return name[:limit]
}

func asciiEarly(value string) string {
	if len(value) <= 10 || value[10] != 'T' {
		return value
	}
	return value[:10]
}

func breakGuard(names []string, limit int) {
	for _, name := range names {
		if len(name) <= limit {
			break
		}
		_ = strings.ToValidUTF8(name[:limit], "")
	}
}

func asciiBoundary(value string) string {
	if len(value) > 10 && value[10] == 't' {
		return value[:10] + "T" + value[11:]
	}
	return value
}
`
	result := runOnePedanticRule(t, "string-rune-truncation", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("string-rune-truncation negative result = %#v", result)
	}
}

func TestStringRuneTruncationHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/runetruncation\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed(date string) string {
	if len(date) > 10 {
		//glippy:ignore string-rune-truncation -- ISO dates are ASCII
		return date[:10]
	}
	return date
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated(name string) string {
	if len(name) > 10 {
		return name[:10]
	}
	return name
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid(name string) string {
	var broken string = 1
	_ = broken
	if len(name) > 10 {
		return name[:10]
	}
	return name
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
				"string-rune-truncation": rules.SeverityError,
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
		t.Fatalf("string-rune-truncation policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "string-rune-truncation" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed string-rune-truncation result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded string-rune-truncation result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestStringRuneTruncationMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"string-rune-truncation": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 string-rune-truncation selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("string-rune-truncation")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetNursery}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeBlockStmt,
				rules.NodeCaseClause,
				rules.NodeCommClause,
			},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("string-rune-truncation metadata = %#v, found = %v", metadata, found)
	}
}

func TestStringRuneTruncationRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewStringRuneTruncationRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkStringRuneTruncationPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"string-rune-truncation",
		"package sample\nfunc run(name string, limit int) string {\n\tif len(name) > limit {\n\t\treturn name[:limit]\n\t}\n\treturn name\n}\n",
	)
}
