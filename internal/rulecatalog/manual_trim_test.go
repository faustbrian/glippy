package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const manualTrimInput = `package sample

import (
	"bytes"
	"runtime"
	"strings"
	str "strings"
)

const prefix = "a string value"

var global = "-"

type record struct{ name string }

type blob []byte

func (b blob) size() int { return len(b) }

func generic[S ~[]byte](value S, affix []byte) S {
	if bytes.HasPrefix(value, affix) {
		value = value[len(affix):]
	}
	return value
}

func genericMap[M ~map[string]string](m M, k, p string) {
	if strings.HasPrefix(m[k], p) {
		m[k] = m[k][len(p):]
	}
}

func run(
	s, p string,
	data, part blob,
	items []string,
	i int,
	r *record,
	t record,
	n struct{ r record },
	index map[string]string,
	count func() int,
) {
	if strings.HasPrefix(s, prefix) {
		s = s[len(prefix):]
	}
	if strings.HasSuffix(s, p) {
		s = s[:len(s)-len(p)]
	}
	if strings.HasSuffix(s, ".json") {
		s = s[0:len(s)-5]
	}
	if strings.HasPrefix(s, "test") {
		s = s[4:]
	}
	if strings.HasPrefix(s, "test") {
		s = s[len("test"):]
	}
	if (str.HasPrefix(s, p)) {
		s = (s[len(p):])
	}
	if bytes.HasPrefix(data, part) {
		data = data[len(part):]
	}
	if bytes.HasSuffix(data, part) {
		data = data[:len(data)-len(part)]
	}
	if strings.HasPrefix(items[i], p) {
		items[i] = items[i][len(p):]
	}
	if strings.HasPrefix(r.name, p) {
		r.name = r.name[len(p):]
	}
	if strings.HasPrefix(t.name, p) {
		t.name = t.name[len(p):]
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, global, -1)
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p /* old */, "x", i)
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, str.ToUpper(p), 1)
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, r.name, 1)
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, t.name, count())
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, n.r.name, 1)
	}
	if strings.Contains(s, p) {
		s = strings.Replace(s, p, "", runtime.MemProfileRate)
	}
	if bytes.Contains(data, part) {
		data = bytes.Replace(data, part, nil, -1)
	}
	if strings.HasPrefix(index[p], p) {
		index[p] = index[p][len(p):]
	}
	if strings.HasPrefix(global, p) {
		global = global[len(p):]
	}
	captured := s
	defer func() { _ = captured }()
	if strings.HasPrefix(captured, p) {
		captured = captured[len(p):]
	}
	addressed := s
	_ = &addressed
	if strings.HasPrefix(addressed, p) {
		addressed = addressed[len(p):]
	}
	other := data
	_ = other.size()
	if bytes.HasPrefix(other, part) {
		other = other[len(part):]
	}
	_ = func() string {
		inner := prefix
		if strings.HasPrefix(inner, p) {
			inner = inner[len(p):]
		}
		return inner
	}()
	if strings.HasPrefix(s, p) { // trimmed
		s = s[len(p):]
	}
	_ = generic(data, part)
}
`

func TestManualTrimReportsCheckedTrimmingWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "manual-trim", manualTrimInput)
	trim := func(text, function, replacement string) expectedSimplification {
		return expectedSimplification{
			text: text,
			message: "replace this if statement with an unconditional " + function,
			replacement: replacement,
		}
	}
	assertSimplifications(
		t,
		manualTrimInput,
		result,
		"manual-trim",
		"use-unconditional-trim",
		[]expectedSimplification{
			trim(
				"bytes.HasPrefix(value, affix)",
				"bytes.TrimPrefix",
				"value = bytes.TrimPrefix(value, affix)",
			),
			trim("strings.HasPrefix(m[k], p)", "strings.TrimPrefix", ""),
			trim(
				"strings.HasPrefix(s, prefix)",
				"strings.TrimPrefix",
				"s = strings.TrimPrefix(s, prefix)",
			),
			trim(
				"strings.HasSuffix(s, p)",
				"strings.TrimSuffix",
				"s = strings.TrimSuffix(s, p)",
			),
			trim(
				"strings.HasSuffix(s, \".json\")",
				"strings.TrimSuffix",
				"s = strings.TrimSuffix(s, \".json\")",
			),
			trim(
				"strings.HasPrefix(s, \"test\")",
				"strings.TrimPrefix",
				"s = strings.TrimPrefix(s, \"test\")",
			),
			trim(
				"strings.HasPrefix(s, \"test\")",
				"strings.TrimPrefix",
				"s = strings.TrimPrefix(s, \"test\")",
			),
			trim("(str.HasPrefix(s, p))", "str.TrimPrefix", "s = str.TrimPrefix(s, p)"),
			trim(
				"bytes.HasPrefix(data, part)",
				"bytes.TrimPrefix",
				"data = bytes.TrimPrefix(data, part)",
			),
			trim(
				"bytes.HasSuffix(data, part)",
				"bytes.TrimSuffix",
				"data = bytes.TrimSuffix(data, part)",
			),
			trim("strings.HasPrefix(items[i], p)", "strings.TrimPrefix", ""),
			trim("strings.HasPrefix(r.name, p)", "strings.TrimPrefix", ""),
			trim("strings.HasPrefix(t.name, p)", "strings.TrimPrefix", ""),
			trim(
				"strings.Contains(s, p)",
				"strings.Replace",
				"s = strings.Replace(s, p, global, -1)",
			),
			trim(
				"strings.Contains(s, p)",
				"strings.Replace",
				"s = strings.Replace(s, p /* old */, \"x\", i)",
			),
			trim("strings.Contains(s, p)", "strings.Replace", ""),
			trim("strings.Contains(s, p)", "strings.Replace", ""),
			trim("strings.Contains(s, p)", "strings.Replace", ""),
			trim("strings.Contains(s, p)", "strings.Replace", ""),
			trim(
				"strings.Contains(s, p)",
				"strings.Replace",
				"s = strings.Replace(s, p, \"\", runtime.MemProfileRate)",
			),
			trim("bytes.Contains(data, part)", "bytes.Replace", ""),
			trim("strings.HasPrefix(index[p], p)", "strings.TrimPrefix", ""),
			trim("strings.HasPrefix(global, p)", "strings.TrimPrefix", ""),
			trim("strings.HasPrefix(captured, p)", "strings.TrimPrefix", ""),
			trim("strings.HasPrefix(addressed, p)", "strings.TrimPrefix", ""),
			trim("bytes.HasPrefix(other, part)", "bytes.TrimPrefix", ""),
			trim(
				"strings.HasPrefix(inner, p)",
				"strings.TrimPrefix",
				"inner = strings.TrimPrefix(inner, p)",
			),
			{
				text: "strings.HasPrefix(s, p)",
				message: "replace this if statement with an unconditional strings.TrimPrefix",
				withheld: true,
			},
		},
	)
	fixed := manualTrimInput
	for _, replacement := range
		[]struct {
			old, new string
		}{
			{
				"if bytes.HasPrefix(value, affix) {\n\t\tvalue = value[len(affix):]\n\t}",
				"value = bytes.TrimPrefix(value, affix)",
			},
			{
				"if strings.HasPrefix(s, prefix) {\n\t\ts = s[len(prefix):]\n\t}",
				"s = strings.TrimPrefix(s, prefix)",
			},
			{
				"if strings.HasSuffix(s, p) {\n\t\ts = s[:len(s)-len(p)]\n\t}",
				"s = strings.TrimSuffix(s, p)",
			},
			{
				"if strings.HasSuffix(s, \".json\") {\n\t\ts = s[0:len(s)-5]\n\t}",
				"s = strings.TrimSuffix(s, \".json\")",
			},
			{
				"if strings.HasPrefix(s, \"test\") {\n\t\ts = s[4:]\n\t}",
				"s = strings.TrimPrefix(s, \"test\")",
			},
			{
				"if strings.HasPrefix(s, \"test\") {\n\t\ts = s[len(\"test\"):]\n\t}",
				"s = strings.TrimPrefix(s, \"test\")",
			},
			{
				"if (str.HasPrefix(s, p)) {\n\t\ts = (s[len(p):])\n\t}",
				"s = str.TrimPrefix(s, p)",
			},
			{
				"if bytes.HasPrefix(data, part) {\n\t\tdata = data[len(part):]\n\t}",
				"data = bytes.TrimPrefix(data, part)",
			},
			{
				"if bytes.HasSuffix(data, part) {\n\t\tdata = data[:len(data)-len(part)]\n\t}",
				"data = bytes.TrimSuffix(data, part)",
			},
			{
				"if strings.Contains(s, p) {\n\t\ts = strings.Replace(s, p, global, -1)\n\t}",
				"s = strings.Replace(s, p, global, -1)",
			},
			{
				"if strings.Contains(s, p) {\n\t\ts = strings.Replace(s, p /* old */, \"x\", i)\n\t}",
				"s = strings.Replace(s, p /* old */, \"x\", i)",
			},
			{
				"if strings.Contains(s, p) {\n\t\ts = strings.Replace(s, p, \"\", runtime.MemProfileRate)\n\t}",
				"s = strings.Replace(s, p, \"\", runtime.MemProfileRate)",
			},
			{
				"if strings.HasPrefix(inner, p) {\n\t\t\tinner = inner[len(p):]\n\t\t}",
				"inner = strings.TrimPrefix(inner, p)",
			},
		} {
		if !strings.Contains(fixed, replacement.old) {
			t.Fatalf("manual-trim fixture lacks %q", replacement.old)
		}
		fixed = strings.Replace(fixed, replacement.old, replacement.new, 1)
	}
	assertFixedSourceIsClean(t, manualTrimInput, result, "manual-trim", fixed)
}

func TestManualTrimIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

func foo(string) int { return 0 }

func gen() string { return "" }

func pair() (string, string) { return "", "" }

func quad() (string, string, string, int) { return "", "", "", 0 }

func run(id1, id2, s1, s2 string, b1, b2 []byte, x []string, i int, holder struct{ id string }) {
	const n = 14
	if strings.HasPrefix(id1, s1) {
		id1 = strings.TrimPrefix(id1, s1)
	}
	if strings.HasSuffix(id1, s1) {
		id1 = strings.TrimSuffix(id1, s1)
	}
	if bytes.HasPrefix(b1, b2) {
		b1 = bytes.TrimPrefix(b1, b2)
	}
	if strings.HasSuffix(id1, s1) {
		id1 = strings.TrimRight(id1, s1)
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[14:]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[n:]
	}
	if bytes.HasPrefix(b1, []byte("ab")) {
		b1 = b1[2:]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[:len(id1)+len(s2)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[:len(s2)-len(id1)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[:len(id1)-len(id1)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[1:len(id1)-len(s2)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[i:len(id1)-len(s2)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[:len(s2)]
	}
	if strings.HasSuffix(id1, s2) {
		id1 = id1[:]
	}
	if strings.HasSuffix(id1, ".json") {
		id1 = id1[:len(id1)-4]
	}
	if strings.HasPrefix(id1, gen()) {
		id1 = id1[len(gen()):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[foo(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[utf8.RuneLen('x'):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(id1):]
	}
	if strings.HasPrefix(id1, "test") {
		id1 = id1[5:]
	}
	if strings.HasPrefix(id1, "test") {
		id1 = id1[i:]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1)+1:]
	}
	if strings.HasPrefix(id1, s1) {
		id2 = id1[len(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):15]
	}
	if bytes.HasPrefix(b1, b2) {
		b1 = b1[len(b2):len(b1):len(b1)]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id2[len(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):]
		id1 += ""
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):]
	} else {
		id1 = "game over"
	}
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):]
		println(id1)
	}
	if strings.Contains(id1, s1) {
		id1 = id1[:]
	}
	if strings.EqualFold(id1, s1) {
		id1 = id1[len(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 = strings.Replace(id1, s1, "", 1)
	}
	if strings.Contains(id1, s1) {
		id1 = strings.ReplaceAll(id1, s1, "")
	}
	if strings.Contains(id1, s1) {
		id1 = strings.Replace(id1, s2, "", 1)
	}
	if strings.Contains(id1, s1) {
		id1 = strings.Replace(id2, s1, "", 1)
	}
	if strings.Contains(id1, s1) {
		id1 = strings.Replace(quad())
	}
	if strings.Contains(id1, s1) {
		id1 = gen()
	}
	if strings.HasPrefix(pair()) {
		id1 = id1[len(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1 += id1[len(s1):]
	}
	if strings.HasPrefix(id1, s1) {
		id1, id2 = id1[len(s1):], id2
	}
	if strings.HasPrefix(id1, s1) {
		id3 := id1[len(s1):]
		_ = id3
	}
	if strings.HasPrefix(id1, s1) {
		println(id1)
	}
	if strings.HasPrefix(x[i], s1) {
		x[i+1] = x[i][len(s1):]
	}
	if strings.HasPrefix(x[i], s1) {
		x[i] = x[0][len(s1):]
	}
	if strings.HasPrefix(holder.id, s1) {
		holder.id = holder.id[len("x"):]
	}
	if id := id1; strings.HasPrefix(id, s1) {
		id1 = id[len(s1):]
	}
	if strings.HasPrefix(s1, "\xff\xfe") {
		s1 = s1[2:]
	} else if strings.HasPrefix(s1, "\xef\xbb\xbf") {
		s1 = s1[3:]
	}
	if !strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):]
	}
	_, _, _, _ = id1, id2, s1, b1
}

func shadow(id1, s1 string) string {
	len := func(string) int { return 0 }
	if strings.HasPrefix(id1, s1) {
		id1 = id1[len(s1):]
	}
	if strings.HasSuffix(id1, s1) {
		id1 = id1[:len(id1)-len(s1)]
	}
	return id1
}
`
	result := runOnePedanticRule(t, "manual-trim", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("manual-trim negative result = %#v", result)
	}
}

// TestManualTrimLeavesOverlappingRulesTheirFindings checks that the guarded
// TrimPrefix form stays with the modernize rule's stringscutprefix
// analyzer, the guarded TrimRight form stays with exact-suffix-as-cutset,
// and both report alongside manual-trim in one run.
func TestManualTrimLeavesOverlappingRulesTheirFindings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/manualtrim\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import "strings"

func cut(s, p string) string {
	if strings.HasPrefix(s, p) {
		s = strings.TrimPrefix(s, p)
	}
	return s
}

func cutset(s, p string) string {
	if strings.HasSuffix(s, p) {
		s = strings.TrimRight(s, p)
	}
	return s
}

func manual(s, p string) string {
	if strings.HasPrefix(s, p) {
		s = s[len(p):]
	}
	return s
}

func folded(a, b string) bool {
	return strings.ToLower(a) == strings.ToLower(b) && strings.Index(a, b) >= 0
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
				"manual-trim": rules.SeverityWarn,
				"modernize": rules.SeverityWarn,
				"exact-suffix-as-cutset": rules.SeverityWarn,
				"inefficient-string-comparison": rules.SeverityWarn,
				"index-for-contains": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("overlap result = %#v", result)
	}
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.RuleID + ":" + diagnostic.MessageKey)
	}
	want := []string{
		"modernize:stringscutprefix",
		"exact-suffix-as-cutset:exact-suffix-as-cutset",
		"manual-trim:manual-trim",
		"inefficient-string-comparison:use-equal-fold",
		"index-for-contains:index-for-contains",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("overlap diagnostics = %q, want %q", got, want)
	}
}

func TestManualTrimMetadata(t *testing.T) {
	t.Parallel()

	assertSimplificationMetadata(
		t,
		"manual-trim",
		[]rules.NodeKind{rules.NodeIfStmt},
		"use-unconditional-trim",
	)
}

func TestManualTrimRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewManualTrimRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkManualTrimPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"manual-trim",
		"package sample\nimport \"strings\"\nfunc run(s, p string) string {\n\tif strings.HasPrefix(s, p) {\n\t\ts = s[len(p):]\n\t}\n\treturn s\n}\n",
	)
}
