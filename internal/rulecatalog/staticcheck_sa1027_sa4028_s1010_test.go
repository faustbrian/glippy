package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const misalignedAtomicInput = `package sample

import (
	"sync/atomic"

	"example.com/atomics/counters"
)

type T struct {
	A int64
	B int32
	C int64
}

type aligned struct {
	A int64
	B int32
	D int32
	C int64
}

type outer struct {
	flag bool
	T
}

type T2 struct {
	C int64
}

type outer2 struct {
	pad int32
	T2
}

type mid struct {
	pad int32
	t   T
}

type holder struct {
	inner *T
}

type misT struct {
	A int32
	B int64
	C int32
}

type safe struct {
	flag  bool
	count atomic.Int64
}

var global int64

var gv T

var packageAddress = &gv.C

func fn() {
	var v T
	atomic.AddInt64(&v.A, 0)
	atomic.AddInt64(&v.C, 0)
	atomic.LoadInt64(&v.C)
	atomic.OrInt64(&v.C, 1)
}

func fn2(t *T) {
	addr := &t.C
	if true {
		atomic.LoadInt64(addr)
	} else {
		_ = addr
	}
}

func promoted(o *outer, p *outer2, h holder, a *aligned, m mid) {
	atomic.StoreUint64((*uint64)(nil), 0)
	atomic.SwapInt64(&o.C, 1)
	atomic.AndInt64(&p.C, 1)
	atomic.CompareAndSwapInt64(&(h.inner.C), 0, 1)
	atomic.AddInt64(&a.C, 1)
	atomic.AddInt64(&m.t.C, 1)
	atomic.AddInt64(&global, 1)
	atomic.AddInt64(&counters.Hits, 1)
	atomic.AddInt64(&counters.Box.C, 1)
	atomic.LoadInt64(&gv.C)
	atomic.LoadInt64(packageAddress)
}

func indexed(i int, s []T, mis []misT, pa *[2]T) {
	var arr [2]T
	atomic.AddInt64(&arr[0].A, 1)
	atomic.AddInt64(&arr[1].A, 1)
	atomic.AddInt64(&pa[1].A, 1)
	atomic.AddInt64(&s[i].A, 1)
	atomic.AddInt64(&mis[i].B, 1)
	var ts [3]T
	atomic.AddInt64(&ts[i].A, 1)
	var grid [2][2]misT
	atomic.AddInt64(&grid[i][0].B, 1)
	var tgrid [2][3]T
	atomic.AddInt64(&tgrid[i][0].A, 1)
}

func generic[S ~[]T](s S) {
	atomic.AddInt64(&s[0].C, 1)
}

type counter[K comparable] struct {
	key  K
	hits int64
}

func (c *counter[K]) inc() {
	atomic.AddInt64(&c.hits, 1)
}

func f[K comparable](s []counter[K], i int) {
	atomic.AddInt64(&s[i].hits, 1)
}

type boxed[K any] struct {
	pad  [2]K
	hits int64
}

func (b *boxed[K]) inc() {
	atomic.AddInt64(&b.hits, 1)
}

type wrapped[K any] struct {
	inner struct{ k K }
	hits  int64
}

func (w *wrapped[K]) inc() {
	atomic.AddInt64(&w.hits, 1)
}

func reassigned(t *T, other *int64, list []*int64) {
	t.A = 0
	addr := &t.C
	addr = other
	atomic.LoadInt64(addr)
	var taken = &t.C
	_ = &taken
	atomic.LoadInt64(taken)
	var declared *int64 = &t.C
	atomic.LoadInt64(declared)
	first, second := &t.C, &t.A
	atomic.LoadInt64(first)
	atomic.LoadInt64(second)
	pair, ok := pick(t)
	_ = ok
	atomic.LoadInt64(pair)
	var none *int64
	atomic.LoadInt64(none)
	var a, b = pick(t)
	_ = b
	atomic.LoadInt64(a)
	cur := &t.C
	for _, cur = range list {
	}
	atomic.LoadInt64(cur)
	wrappedCur := &t.C
	for _, (wrappedCur) = range list {
	}
	atomic.LoadInt64(wrappedCur)
	for range list {
	}
}

func pick(t *T) (*int64, bool) { return &t.C, true }

func typed(s *safe) {
	s.count.Add(1)
	atomic.AddInt32(new(int32), 1)
}
`

func runMisalignedAtomicField(t *testing.T, goarch string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/atomics\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), misalignedAtomicInput)
	writeFixture(
		t,
		filepath.Join(root, "counters", "counters.go"),
		"package counters\n\nvar Hits int64\n\nvar Box struct {\n\tA int32\n\tC int64\n}\n",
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
				"misaligned-atomic-field": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			GOOS: "linux",
			GOARCH: goarch,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf("misaligned-atomic-field %s = %#v, %v", goarch, result, err)
	}
	return result
}

func TestMisalignedAtomicFieldReportsMisalignedFieldsOn32BitTargets(t *testing.T) {
	t.Parallel()

	result := runMisalignedAtomicField(t, "386")
	assertRuleRanges(
		t,
		misalignedAtomicInput,
		result,
		"misaligned-atomic-field",
		"misaligned-atomic-field",
		[]string{
			"atomic.AddInt64(&v.C, 0)",
			"atomic.LoadInt64(&v.C)",
			"atomic.OrInt64(&v.C, 1)",
			"atomic.LoadInt64(addr)",
			"atomic.AndInt64(&p.C, 1)",
			"atomic.CompareAndSwapInt64(&(h.inner.C), 0, 1)",
			"atomic.AddInt64(&counters.Box.C, 1)",
			"atomic.LoadInt64(&gv.C)",
			"atomic.AddInt64(&arr[1].A, 1)",
			"atomic.AddInt64(&pa[1].A, 1)",
			"atomic.AddInt64(&mis[i].B, 1)",
			"atomic.AddInt64(&grid[i][0].B, 1)",
			"atomic.LoadInt64(declared)",
			"atomic.LoadInt64(first)",
		},
	)
	want := []string{
		"address of non 64-bit aligned field C passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.LoadInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.OrInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.LoadInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.AndInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.CompareAndSwapInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.LoadInt64",
		"address of non 64-bit aligned field A passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field A passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field B passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field B passed to sync/atomic.AddInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.LoadInt64",
		"address of non 64-bit aligned field C passed to sync/atomic.LoadInt64",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] ||
			diagnostic.Help !=
				"use atomic.Int64 or atomic.Uint64, or move the field to the start of the struct" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("misaligned-atomic-field diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMisalignedAtomicFieldIgnores64BitTargets(t *testing.T) {
	t.Parallel()

	result := runMisalignedAtomicField(t, "amd64")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("misaligned-atomic-field amd64 = %#v", result.Files)
	}
}

func TestMisalignedAtomicFieldRejectsIncompleteContexts(t *testing.T) {
	t.Parallel()

	rule := rules.NewMisalignedAtomicFieldRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %v, %v", findings, err)
	}
	const input = "package sample\n\nimport \"sync/atomic\"\n\ntype T struct {\n\tA int32\n\tC int64\n}\n\nfunc fn(t *T) { atomic.AddInt64(&t.C, 1) }\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("example.com/sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	files := []rules.PackageFile{
		rules.NewPackageFile(other, nil, fileSet, true),
		rules.NewPackageFile(other, syntax, fileSet, false),
		rules.NewPackageFile(other, syntax, fileSet, true),
	}
	withoutSizes := rules.NewPackageContext(
		fileSet,
		"example.com/sample",
		package_,
		info,
		nil,
		false,
		files,
		nil,
		rules.OptionSet{},
		rules.PackageTests{},
	)
	if findings, err := rule.RunPackage(withoutSizes); err == nil || findings != nil {
		t.Fatalf("RunPackage without sizes = %v, %v", findings, err)
	}
	mismatched := rules.NewPackageContext(
		fileSet,
		"example.com/sample",
		package_,
		info,
		types.SizesFor("gc", "386"),
		false,
		files,
		nil,
		rules.OptionSet{},
		rules.PackageTests{},
	)
	if findings, err := rule.RunPackage(mismatched); err == nil || findings != nil {
		t.Fatalf("RunPackage with an unmapped file = %v, %v", findings, err)
	}
}

func TestModuloByOneReportsRemaindersByLiteralOne(t *testing.T) {
	t.Parallel()

	input := `package sample

const one = 1

func fn(a int, b uint, c int64) int {
	_ = a % 1
	_ = a % 2
	_ = b % 1
	_ = a % (1)
	_ = a % -(-1)
	_ = a % one
	_ = a % -1
	_ = 1 % a
	_ = a % ^-2
	_ = a % 1.0
	c %= 1
	c %= 2
	c += 1
	if a%1 == 0 {
		return 0
	}
	return a & 1
}
`
	result := runRulesOnSource(t, input, "modulo-by-one", "tautological-comparison")
	assertRuleRanges(
		t,
		input,
		result,
		"modulo-by-one",
		"modulo-by-one",
		[]string{"a % 1", "b % 1", "a % (1)", "a % -(-1)", "c %= 1", "a%1"},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "x % 1 is always zero" ||
			diagnostic.Help !=
				"divide by the intended number, or remove the remainder" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("modulo-by-one diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantSliceLengthReportsLengthHighIndexesWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

type box struct{ items []int }

func fn(values []int, text string, b box, other []int) {
	var s [5]int
	_ = s[:len(s)]
	_ = values[1:len(values)]
	_ = text[2:len(text)]
	_ = values[: /* keep */ len(values)]
	_ = (values)[:len(values)]
	_ = values[:(len(values))]
	_ = values[:len(/* inside */ values)]
	_ = values[:len(other)]
	_ = b.items[:len(b.items)]
	_ = values[1:len(values):len(values)]
	_ = values[:len(values)-1]
	_ = values[:cap(values)]
}

func shadowed() {
	var s [5]int
	len := func(s [5]int) int { return -1 }
	_ = s[:len(s)]
}

func selector(values []int) {
	_ = values[:fn2.n(values)]
}

type helper struct{}

func (helper) n([]int) int { return 0 }

var fn2 helper
`
	result := runOnePedanticRule(t, "redundant-slice-length", input)
	assertRuleRanges(
		t,
		input,
		result,
		"redundant-slice-length",
		"redundant-slice-length",
		[]string{
			"len(s)",
			"len(values)",
			"len(text)",
			"len(values)",
			"len(values)",
			"(len(values))",
			"len(/* inside */ values)",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	helps := []string{
		"remove len(s) from the slice expression",
		"remove len(values) from the slice expression",
		"remove len(text) from the slice expression",
		"remove len(values) from the slice expression",
		"remove len(values) from the slice expression",
		"remove len(values) from the slice expression",
		"remove len(values) from the slice expression",
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.Message !=
			"should omit second index in slice, s[a:len(s)] is identical to s[a:]" ||
			diagnostic.Help != helps[index] {
			t.Fatalf("redundant-slice-length diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	withheld := diagnostics[len(diagnostics) - 1]
	if len(withheld.Fixes) != 0 ||
		len(withheld.WithheldFixes) != 1 ||
		withheld.WithheldFixes[0].Name != "remove-slice-length" {
		t.Fatalf("redundant-slice-length withheld fix = %#v", withheld)
	}
	fixable := diagnostics[:len(diagnostics) - 1]
	for index, diagnostic := range fixable {
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-slice-length" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe {
			t.Fatalf("redundant-slice-length fix[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, fixable)
	for _, expected := range
		[]string{
			"_ = s[:]\n",
			"_ = values[1:]\n",
			"_ = text[2:]\n",
			"_ = values[: /* keep */ ]\n\t_ = (values)[:]\n\t_ = values[:]\n",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf(
				"redundant-slice-length fixed source lacks %q:\n%s",
				expected,
				fixed,
			)
		}
	}
}

func TestStaticcheckPortsRejectWrongNodesAndContexts(t *testing.T) {
	t.Parallel()

	modulo := rules.NewModuloByOneRule().(rules.TypesRule)
	slice := rules.NewRedundantSliceLengthRule().(rules.TypesRule)
	if findings, err := modulo.RunTypes(nil, &ast.BinaryExpr{}); err == nil || findings != nil {
		t.Fatalf("modulo-by-one RunTypes(nil) = %v, %v", findings, err)
	}
	if findings, err := slice.RunTypes(nil, &ast.SliceExpr{}); err == nil || findings != nil {
		t.Fatalf("redundant-slice-length RunTypes(nil) = %v, %v", findings, err)
	}
	if findings, err := slice.RunTypes(nil, &ast.BinaryExpr{}); err == nil || findings != nil {
		t.Fatalf("redundant-slice-length RunTypes(binary) = %v, %v", findings, err)
	}
}

// runRulesOnSource runs the named rules, and only those, on one source file.
func runRulesOnSource(t *testing.T, input string, ruleIDs ...string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rules\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runRulesInDirectory(t, root, ruleIDs...)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.SourceProblems) != 0 ||
		len(result.Files) != 1 {
		t.Fatalf("rules on source = %#v", result)
	}
	return result
}
