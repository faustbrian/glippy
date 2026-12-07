package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestTemporaryVariableSwapReportsGocriticCases(t *testing.T) {
	t.Parallel()

	input := `package sample

type pair struct {
	first  int
	second int
}

func fieldSwap(p *pair) {
	tmp := p.first
	p.first = p.second
	p.second = tmp
}

func varSwap(x, y int) {
	tmp := x
	x = y
	y = tmp
	_, _ = x, y
}

func pointersSwap1(x, y *int) {
	tmp := *x
	*x = *y
	*y = tmp
}

func indexSwap(values []int, i, j int) {
	tmp := values[i]
	values[i] = values[j]
	values[j] = tmp
}

func caseSwap(x, y int, ok bool) {
	switch {
	case ok:
		tmp := x
		x = y
		y = tmp
	}
	_, _ = x, y
}

func selectSwap(x, y int, ch chan int) {
	select {
	case <-ch:
		tmp := x
		x = y
		y = tmp
	}
	_, _ = x, y
}

func reused(x, y int) int {
	tmp := x
	x = y
	y = tmp
	return tmp + x + y
}

func commented(x, y int) {
	tmp := x
	x = y // swap
	y = tmp
	_, _ = x, y
}

func otherSource(x, y, z int) {
	tmp := x
	x = y
	y = z
	_, _, _ = x, y, tmp
}

func fieldSwapOK(p *pair) {
	p.first, p.second = p.second, p.first
}

func notSwap(x, y int) {
	tmp := x
	y = x
	y = tmp
	_ = y
}

func callOperand(values []int, next func() int) {
	tmp := values[next()]
	values[next()] = values[0]
	values[0] = tmp
}

type node struct{ next *node }

func linkedNext(n *node) {
	tmp := n
	n = n.next
	n.next = tmp
}

func indexedByFirst(a []int, i int) {
	tmp := i
	i = a[i]
	a[i] = tmp
}

func constantIndexes(values []int) {
	tmp := values[0]
	values[0] = values[0]
	values[0] = tmp
}

type link struct{ next *cell }

type cell struct{ v *cell }

func aliased(a, b *link) {
	tmp := a.next
	a.next = b.next.v
	b.next.v = tmp
}

func valueFields(q pair, grid [][]int, arrays *[2]int, m map[string]int) {
	tmp := q.first
	q.first = q.second
	q.second = tmp
	tmp2 := grid[0][1]
	grid[0][1] = grid[1][0]
	grid[1][0] = tmp2
	tmp3 := arrays[0]
	arrays[0] = arrays[1]
	arrays[1] = tmp3
	tmp4 := m["a"]
	m["a"] = m["b"]
	m["b"] = tmp4
	_ = q
}
`
	result := runOnePedanticRule(t, "temporary-variable-swap", input)
	assertRuleRanges(
		t,
		input,
		result,
		"temporary-variable-swap",
		"temporary-variable-swap",
		[]string{
			"tmp := p.first\n\tp.first = p.second\n\tp.second = tmp",
			"tmp := x\n\tx = y\n\ty = tmp",
			"tmp := *x\n\t*x = *y\n\t*y = tmp",
			"tmp := values[i]\n\tvalues[i] = values[j]\n\tvalues[j] = tmp",
			"tmp := x\n\t\tx = y\n\t\ty = tmp",
			"tmp := x\n\t\tx = y\n\t\ty = tmp",
			"tmp := x\n\tx = y\n\ty = tmp",
			"tmp := x\n\tx = y // swap\n\ty = tmp",
			"tmp := a.next\n\ta.next = b.next.v\n\tb.next.v = tmp",
			"tmp := q.first\n\tq.first = q.second\n\tq.second = tmp",
			"tmp2 := grid[0][1]\n\tgrid[0][1] = grid[1][0]\n\tgrid[1][0] = tmp2",
			"tmp3 := arrays[0]\n\tarrays[0] = arrays[1]\n\tarrays[1] = tmp3",
			"tmp4 := m[\"a\"]\n\tm[\"a\"] = m[\"b\"]\n\tm[\"b\"] = tmp4",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"swap through a temporary variable; write p.first, p.second = p.second, p.first" ||
		diagnostics[0].Help !=
			"replace the three statements with p.first, p.second = p.second, p.first" {
		t.Fatalf("temporary-variable-swap message = %#v", diagnostics[0])
	}
	if len(diagnostics[6].Fixes) != 0 || len(diagnostics[6].WithheldFixes) != 0 {
		t.Fatalf("reused temporary fix = %#v", diagnostics[6])
	}
	if len(diagnostics[7].Fixes) != 0 ||
		len(diagnostics[7].WithheldFixes) != 1 ||
		diagnostics[7].WithheldFixes[0].Name != "use-tuple-assignment" {
		t.Fatalf("commented swap fix = %#v", diagnostics[7])
	}
	// Swaps reached through a pointer (p.first on *pair, *x, a.next and
	// b.next.v, a slice element of a slice, an index through *[2]int)
	// are reported without a fix, because aliasing can move one location
	// when the other is written.
	for _, index := range []int{0, 2, 8, 10, 11} {
		if len(diagnostics[index].Fixes) != 0 ||
			len(diagnostics[index].WithheldFixes) != 0 {
			t.Fatalf(
				"temporary-variable-swap pointer fix[%d] = %#v",
				index,
				diagnostics[index],
			)
		}
	}
	fixable := []rules.Diagnostic{
		diagnostics[1],
		diagnostics[3],
		diagnostics[4],
		diagnostics[5],
		diagnostics[9],
		diagnostics[12],
	}
	for index, diagnostic := range fixable {
		if len(diagnostic.Fixes) != 1 || diagnostic.Fixes[0].Safety != rules.FixSafe {
			t.Fatalf("temporary-variable-swap fix[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, fixable)
	for _, expected := range
		[]string{
			"x, y = y, x\n\t_, _ = x, y",
			"values[i], values[j] = values[j], values[i]\n}",
			"q.first, q.second = q.second, q.first\n",
			"m[\"a\"], m[\"b\"] = m[\"b\"], m[\"a\"]\n",
			"\t\tx, y = y, x\n\t}\n\t_, _ = x, y\n}\n\nfunc selectSwap",
			"case <-ch:\n\t\tx, y = y, x\n\t}",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf(
				"temporary-variable-swap fixed source lacks %q:\n%s",
				expected,
				fixed,
			)
		}
	}
}

func TestRegexpCompileConstantReportsConstantPatterns(t *testing.T) {
	t.Parallel()

	input := `package sample

import "regexp"

const digits = "[0-9]+"

var myRegexp, _ = regexp.Compile(` +
		"`pat123`" +
		`)

func warnings() {
	re, err := regexp.Compile(digits)
	if err != nil {
		panic(err)
	}
	_ = re
	_, _ = regexp.Compile((` +
		"`go-critic linter`" +
		`))
	_, _ = regexp.CompilePOSIX("a" + "b")
}

func noWarnings(pat string) {
	_ = regexp.MustCompile(` +
		"`[0-9]+`" +
		`)
	_, _ = regexp.Compile(pat)
	_, _ = regexp.CompilePOSIX(pat)
	compile := regexp.Compile
	_, _ = compile("x")
	_ = regexp.QuoteMeta("x")
}
`
	result := runOnePedanticRule(t, "regexp-compile-constant", input)
	assertRuleRanges(
		t,
		input,
		result,
		"regexp-compile-constant",
		"regexp-compile-constant",
		[]string{
			"regexp.Compile(`pat123`)",
			"regexp.Compile(digits)",
			"regexp.Compile((`go-critic linter`))",
			`regexp.CompilePOSIX("a" + "b")`,
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"regexp.Compile of a constant pattern can only fail because of a bug; use regexp.MustCompile" ||
		diagnostics[3].Help !=
			"compile the pattern once with regexp.MustCompilePOSIX, usually in a package-level variable" {
		t.Fatalf("regexp-compile-constant messages = %#v", diagnostics)
	}
}

func TestWrapperFunctionReportsLongFormsWithFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"image"
	"image/draw"
	"net/http"
	"strings"
	"sync"
	"unicode"
)

func f(s string, b []byte, i draw.Image, r image.Rectangle, p image.Point, o draw.Op, pw *sync.WaitGroup) {
	var wg sync.WaitGroup
	wg.Add(-1)
	pw.Add(-1)
	var buf bytes.Buffer
	buf.Truncate(0)
	strings.SplitN(s, ".", -1)
	strings.Map(unicode.ToTitle, s)
	strings.Replace(s, "a", "b", -1)
	bytes.SplitN(b, []byte(","), -1)
	bytes.Map(unicode.ToUpper, b)
	bytes.Map(unicode.ToLower, b)
	bytes.Map(unicode.ToTitle, b)
	bytes.Replace(b, b, b, -1)
	_ = http.HandlerFunc(http.NotFound)
	draw.DrawMask(i, r, i, p, nil, image.Point{}, o)
	strings.SplitN(s, ".", /* keep */ -1)
}

type counter struct{ sync.WaitGroup }

type ownDone struct{ sync.WaitGroup }

func (*ownDone) Done() {}

type buffered struct{ bytes.Buffer }

func (*buffered) Reset() {}

func embedded(c *counter, o *ownDone, b *buffered) {
	c.Add(-1)
	o.Add(-1)
	b.Truncate(0)
	c.WaitGroup.Add(-1)
}

func nonMatchingArgs(s string, b []byte, i draw.Image, r image.Rectangle, p image.Point, o draw.Op) {
	var wg sync.WaitGroup
	wg.Add(1)
	wg.Add(len(s))
	_ = image.Pt(0, 0)
	var h struct{ fn func(rune) rune }
	strings.Map(h.fn, s)
	strings.Map(func(r rune) rune { return r }, s)
	var buf bytes.Buffer
	buf.Truncate(1)
	strings.Map(nil, s)
	strings.Map(unicode.ToUpper, s)
	bytes.Map(unicode.TurkishCase.ToUpper, b)
	strings.Replace(s, "a", "b", 1)
	strings.SplitN(s, ".", -2)
	bytes.Replace(b, b, b, 1)
	_ = http.HandlerFunc(nil)
	draw.DrawMask(i, r, i, p, i, image.Point{}, o)
	draw.DrawMask(i, r, i, p, nil, image.Point{X: 1}, o)
	_ = strings.Index(s, ":") >= 0
	strings.Split(s, ".")
}
`
	result := runOnePedanticRule(t, "wrapper-function", input)
	assertRuleRanges(
		t,
		input,
		result,
		"wrapper-function",
		"wrapper-function",
		[]string{
			"wg.Add(-1)",
			"pw.Add(-1)",
			"buf.Truncate(0)",
			`strings.SplitN(s, ".", -1)`,
			"strings.Map(unicode.ToTitle, s)",
			`strings.Replace(s, "a", "b", -1)`,
			`bytes.SplitN(b, []byte(","), -1)`,
			"bytes.Map(unicode.ToUpper, b)",
			"bytes.Map(unicode.ToLower, b)",
			"bytes.Map(unicode.ToTitle, b)",
			"bytes.Replace(b, b, b, -1)",
			"http.HandlerFunc(http.NotFound)",
			"draw.DrawMask(i, r, i, p, nil, image.Point{}, o)",
			`strings.SplitN(s, ".", /* keep */ -1)`,
			"c.WaitGroup.Add(-1)",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message != "use WaitGroup.Done instead of the long form" ||
		diagnostics[0].Help != "call WaitGroup.Done" {
		t.Fatalf("wrapper-function message = %#v", diagnostics[0])
	}
	withheld := diagnostics[13]
	if len(withheld.Fixes) != 0 ||
		len(withheld.WithheldFixes) != 1 ||
		withheld.WithheldFixes[0].Name != "use-wrapper-function" {
		t.Fatalf("wrapper-function withheld fix = %#v", withheld)
	}
	if diagnostics[11].Fixes[0].Safety != rules.FixSuggestion {
		t.Fatalf("http.NotFoundHandler fix = %#v", diagnostics[11])
	}
	fixable := append(slices.Clone(diagnostics[:13]), diagnostics[14])
	fixed := applyFirstFixes(t, input, fixable)
	for _, expected := range
		[]string{
			"wg.Done()\n\tpw.Done()",
			"buf.Reset()",
			`strings.Split(s, ".")`,
			"strings.ToTitle(s)",
			`strings.ReplaceAll(s, "a", "b")`,
			`bytes.Split(b, []byte(","))`,
			"bytes.ToUpper(b)",
			"bytes.ToLower(b)",
			"bytes.ToTitle(b)",
			"bytes.ReplaceAll(b, b, b)",
			"_ = http.NotFoundHandler()",
			"draw.Draw(i, r, i, p, o)",
			"c.WaitGroup.Done()",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf("wrapper-function fixed source lacks %q:\n%s", expected, fixed)
		}
	}
}

func TestCapitalizedLocalNameReportsParametersByDefault(t *testing.T) {
	t.Parallel()

	input := `package sample

func f1(IN int) (OUT int) {
	VAR1 := IN
	return VAR1
}

type empty struct{}

func (PN empty) method1(OUT *int) {}

func goodFunc(in, x int) (y, z int) {
	literal := func(Arg int) {}
	_ = literal
	return 0, 0
}

type ExportedType int

func (x ExportedType) capitalizedType(y ExportedType) ExportedType {
	return 0
}
`
	result := runOnePedanticRule(t, "capitalized-local-name", input)
	assertRuleRanges(
		t,
		input,
		result,
		"capitalized-local-name",
		"capitalized-local-name",
		[]string{"IN", "OUT", "PN", "OUT"},
	)
	if message := result.Files[0].Diagnostics[0].Message;
		message != "local name IN should not be capitalized" {
		t.Fatalf("capitalized-local-name message = %q", message)
	}
}

func TestCapitalizedLocalNameReportsLocalsWhenParamsOnlyIsOff(t *testing.T) {
	t.Parallel()

	input := `package sample

func localBody(in int) {
	VAR1, VAR2 := 1, 2
	var X, Y = VAR1, VAR2
	{
		VAR3, VAR4 := X, Y
		VAR5, VAR3 := VAR4, VAR3
		_, _ = VAR3, VAR5
		const (
			Const1 = 1
			c2     = 2
		)
		_ = Const1
	}
	type LocalType int
	v1, v2 := in, 2
	_, _ = v1, v2
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/captlocal\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"capitalized-local-name": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"capitalized-local-name": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"params-only": rules.BooleanOption(false),
					},
				),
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
	assertRuleRanges(
		t,
		input,
		result,
		"capitalized-local-name",
		"capitalized-local-name",
		[]string{"VAR1", "VAR2", "X", "Y", "VAR3", "VAR4", "VAR5", "Const1"},
	)
}

func TestCommentMissingSpaceReportsGroupsWithFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

//this is a comment without leading space

//nolinto

//no inspection something

func f1() {
	//block with
	//several lines
	// already spaced
	//without leading space
}

var (
	// the convention
	//only several
	x = 10
)

//nolint reason

//noinspection this is ignored

/*
multi-line comments
are ignored
*/

/* block */
//after a block comment

//+build
//-foo
//directive: abc
//go:generate abc
//#ifdef foo
//!something
//nolint
//export myfunc
//region GoLand
//endregion
//<editor-fold desc="folding">
//</editor-fold>
//////////// Vertical ////////////////
//
//	code
//go-sumtype:decl Data
//nolint	unused
//extern puts
//sys read(fd int, p []byte) (n int, err error)
//sysnb getpid() (pid int)
func myfunc() {
	_ = x // trailing ok
	_ = x //trailing
}

//line other.go:5
`
	diagnostics := runCommentMissingSpace(t, input)
	want := []string{
		"//this is a comment without leading space",
		"//nolinto",
		"//no inspection something",
		"//block with",
		"//only several",
		"//trailing",
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("comment-missing-space diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		if diagnostic.RuleID != "comment-missing-space" ||
			diagnostic.MessageKey != "comment-missing-space" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("comment-missing-space diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
	if diagnostics[0].Message != "put a space between // and the comment text" ||
		diagnostics[0].Help != "write // followed by a space" ||
		diagnostics[3].Fixes[0].Safety != rules.FixSafe ||
		len(diagnostics[3].Fixes[0].Edits) != 3 {
		t.Fatalf("comment-missing-space diagnostics = %#v", diagnostics)
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	for _, expected := range
		[]string{
			"// this is a comment",
			"\t// block with\n\t// several lines\n\t// already spaced\n\t// without leading space",
			"// only several",
			"_ = x // trailing\n",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf(
				"comment-missing-space fixed source lacks %q:\n%s",
				expected,
				fixed,
			)
		}
	}
	if after := runCommentMissingSpace(t, fixed); len(after) != 0 {
		t.Fatalf("comment-missing-space after fix = %#v", after)
	}
}

func runCommentMissingSpace(t *testing.T, input string) []rules.Diagnostic {
	t.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"comment-missing-space": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result.Diagnostics
}

func TestFlagDereferencedAtDefinitionReportsImmediateDereferences(t *testing.T) {
	t.Parallel()

	input := `package sample

import "flag"

var (
	_ = *flag.Bool("global1", false, "")
	_ = *flag.Float64("global2", 0, "")
)

func shouldWarn(set *flag.FlagSet) {
	_ = *flag.Bool("b", false, "")
	_ = *flag.Duration("d", 0, "")
	_ = *flag.Int("i", 0, "")
	_ = *flag.Int64("i64", 0, "")
	_ = *flag.String("s", "", "")
	_ = *flag.Uint("u", 0, "")
	_ = *flag.Uint64("u64", 0, "")
	_ = *(set.String("name", "", ""))
}

func noDerefUsage(set *flag.FlagSet, p *int) {
	verbose := flag.Bool("b", false, "")
	flag.Parse()
	_ = *verbose
	var s string
	flag.StringVar(&s, "s", "", "")
	_ = *set.Int("i", 0, "") + *p
	_ = *p
	_ = *lookup()
	_ = *flag.Lookup("x")
}

func lookup() *int { return nil }
`
	result := runOnePedanticRule(t, "flag-dereferenced-at-definition", input)
	assertRuleRanges(
		t,
		input,
		result,
		"flag-dereferenced-at-definition",
		"flag-dereferenced-at-definition",
		[]string{
			`*flag.Bool("global1", false, "")`,
			`*flag.Float64("global2", 0, "")`,
			`*flag.Bool("b", false, "")`,
			`*flag.Duration("d", 0, "")`,
			`*flag.Int("i", 0, "")`,
			`*flag.Int64("i64", 0, "")`,
			`*flag.String("s", "", "")`,
			`*flag.Uint("u", 0, "")`,
			`*flag.Uint64("u64", 0, "")`,
			`*(set.String("name", "", ""))`,
			`*set.Int("i", 0, "")`,
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"dereferencing flag.Bool where it is defined reads the default before flags are parsed" ||
		diagnostics[0].Help !=
			"keep the pointer and dereference it after Parse, or use flag.BoolVar" {
		t.Fatalf("flag-dereferenced-at-definition message = %#v", diagnostics[0])
	}
}

func TestGocriticStyleBRulesRejectWrongNodesAndContexts(t *testing.T) {
	t.Parallel()

	typesRules := []rules.TypesRule{
		rules.NewTemporaryVariableSwapRule().(rules.TypesRule),
		rules.NewRegexpCompileConstantRule().(rules.TypesRule),
		rules.NewWrapperFunctionRule().(rules.TypesRule),
		rules.NewCapitalizedLocalNameRule().(rules.TypesRule),
		rules.NewFlagDereferencedAtDefinitionRule().(rules.TypesRule),
	}
	for _, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, &ast.BadExpr{});
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(bad node) = %v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
	nodes := []ast.Node{
		&ast.BlockStmt{},
		&ast.CallExpr{},
		&ast.CallExpr{},
		&ast.FuncDecl{},
		&ast.StarExpr{},
	}
	for index, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, nodes[index]);
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil context) = %v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
	syntax := rules.NewCommentMissingSpaceRule().(rules.SyntaxRule)
	if findings, err := syntax.RunSyntax(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("comment-missing-space RunSyntax(nil) = %v, %v", findings, err)
	}
}
