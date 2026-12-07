package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// runSyntaxStyleRule runs one syntax-tier rule on a single source file.
func runSyntaxStyleRule(t *testing.T, ruleID, input string) []rules.Diagnostic {
	t.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result.Diagnostics
}

// fixableDiagnostics returns the diagnostics that carry a fix.
func fixableDiagnostics(diagnostics []rules.Diagnostic) []rules.Diagnostic {
	var fixable []rules.Diagnostic
	for _, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) != 0 {
			fixable = append(fixable, diagnostic)
		}
	}
	return fixable
}

// requireRangePrefixes checks that each diagnostic covers text and that the
// source from its start begins with the matching prefix.
func requireRangePrefixes(
	t *testing.T,
	input string,
	diagnostics []rules.Diagnostic,
	ruleID string,
	text string,
	prefixes []string,
) {
	t.Helper()
	if len(diagnostics) != len(prefixes) {
		t.Fatalf("%s diagnostics = %#v", ruleID, diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.RuleID != ruleID ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != text ||
			!strings.HasPrefix(input[diagnostic.Range.Start:], prefixes[index]) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
	}
}

func requireMessages(t *testing.T, diagnostics []rules.Diagnostic, want []string) {
	t.Helper()
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v, want %d messages", diagnostics, len(want))
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf(
				"diagnostic[%d].Message = %q, want %q",
				index,
				diagnostic.Message,
				want[index],
			)
		}
	}
}

func TestVerboseAssignmentReportsOperandRepeatsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

type object struct {
	count int
}

func next() *object { return &object{} }

type key struct{ n int }

func verboseAssignments(x, y int, z *int, m map[string]int, ch chan string, s string, a []int, i int, keys map[key]int, b, c bool, v any, ich chan int) {
	var o object

	x = x * 2
	x = x + (x * 2)
	x = x - (y - y)
	y = y & 1
	y = y | 2
	y = y ^ y
	y = y << 3
	y = y >> uint(x)
	y = y &^ (1 << 10)
	y = y + 1
	y = y - 1
	o.count = o.count / 2
	*z = *z % 2
	m["k"] = m["k"] + 1
	s = s + "suffix"
	a[i+1] = a[i+1] + 2
	(x) = (x) + 1
	keys[key{1}] = keys[key{1}] + 1
	x = x + /* keep */ y

	x *= 2
	b = b && c
	v.(*object).count = v.(*object).count + 1
	keys[key{1}] = keys[key{2}] + 1
	keys[key{<-ich}] = keys[key{<-ich}] + 1
	x = (x + y)
	x = y + x
	x = x - y + 1
	next().count = next().count + 1
	m[<-ch] = m[<-ch] + 1
	x, y = x + 1, y
	{
		x := x + 1
		_ = x
	}
}
`
	result := runOnePedanticRule(t, "verbose-assignment", input)
	assertRuleRanges(
		t,
		input,
		result,
		"verbose-assignment",
		"verbose-assignment",
		[]string{
			"x = x * 2",
			"x = x + (x * 2)",
			"x = x - (y - y)",
			"y = y & 1",
			"y = y | 2",
			"y = y ^ y",
			"y = y << 3",
			"y = y >> uint(x)",
			"y = y &^ (1 << 10)",
			"y = y + 1",
			"y = y - 1",
			"o.count = o.count / 2",
			"*z = *z % 2",
			`m["k"] = m["k"] + 1`,
			`s = s + "suffix"`,
			"a[i+1] = a[i+1] + 2",
			"(x) = (x) + 1",
			"keys[key{1}] = keys[key{1}] + 1",
			"x = x + /* keep */ y",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	requireMessages(
		t,
		diagnostics,
		[]string{
			"replace `x = x * 2` with `x *= 2`",
			"replace `x = x + (x * 2)` with `x += (x * 2)`",
			"replace `x = x - (y - y)` with `x -= (y - y)`",
			"replace `y = y & 1` with `y &= 1`",
			"replace `y = y | 2` with `y |= 2`",
			"replace `y = y ^ y` with `y ^= y`",
			"replace `y = y << 3` with `y <<= 3`",
			"replace `y = y >> uint(x)` with `y >>= uint(x)`",
			"replace `y = y &^ (1 << 10)` with `y &^= (1 << 10)`",
			"replace `y = y + 1` with `y++`",
			"replace `y = y - 1` with `y--`",
			"replace `o.count = o.count / 2` with `o.count /= 2`",
			"replace `*z = *z % 2` with `*z %= 2`",
			"replace `m[\"k\"] = m[\"k\"] + 1` with `m[\"k\"]++`",
			"replace `s = s + \"suffix\"` with `s += \"suffix\"`",
			"replace `a[i+1] = a[i+1] + 2` with `a[i+1] += 2`",
			"replace `(x) = (x) + 1` with `(x)++`",
			"replace `keys[key{1}] = keys[key{1}] + 1` with `keys[key{1}]++`",
			"replace `x = x + /* keep */ y` with `x += y`",
		},
	)
	withheld := diagnostics[len(diagnostics) - 1]
	if len(withheld.Fixes) != 0 ||
		len(withheld.WithheldFixes) != 1 ||
		withheld.WithheldFixes[0].Name != "use-assignment-operator" {
		t.Fatalf("verbose-assignment withheld fix = %#v", withheld)
	}
	fixable := fixableDiagnostics(diagnostics)
	if len(fixable) != len(diagnostics) - 1 {
		t.Fatalf("verbose-assignment fixable = %#v", fixable)
	}
	fixed := applyFirstFixes(t, input, fixable)
	for _, expected := range
		[]string{"\tx *= 2\n", "\ty++\n", "\t*z %= 2\n", "\tm[\"k\"]++\n"} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf("verbose-assignment fixed source lacks %q:\n%s", expected, fixed)
		}
	}
	fixed = strings.Replace(fixed, "x = x + /* keep */ y", "x += /* keep */ y", 1)
	requireNoFindingsAfterFix(t, "verbose-assignment", fixed)
}

func TestNestedElseIfReportsElseBlocksHoldingOnlyAnIf(t *testing.T) {
	t.Parallel()

	input := `package sample

func shouldWarn(cond1, cond2 bool) {
	if cond1 {
	} else {
		if cond2 {
			println(123)
		}
	}

	if cond1 {
	} else {
		if cond2 {
		} else {
			if cond1 {
			}
		}
	}
}

func noWarnings(cond1, cond2 bool) {
	if true {
		if true {
			println("1")
		}
	} else {
		if false {
			println("2")
		}
	}

	if cond1 {
	} else if cond2 {
	}

	if true {
	} else {
		if false {
		}
		if true {
		}
	}

	if true {
	} else {
		if true {
		} else {
		}
	}

	if true {
	} else {
		if x := 0; x == 5 {
		}
	}

	if true {
	} else {
		println(cond1)
	}
}
`
	diagnostics := runSyntaxStyleRule(t, "nested-else-if", input)
	requireRangePrefixes(
		t,
		input,
		diagnostics,
		"nested-else-if",
		"else",
		[]string{"else {\n\t\tif cond2 {\n\t\t\tprintln(123)", "else {\n\t\t\tif cond1"},
	)
}

func TestIfElseChainReportsChainsWithTwoElseBranches(t *testing.T) {
	t.Parallel()

	input := `package sample

func suggestSwitch(cond1, cond2, cond3 bool) {
	if cond1 {
	} else if cond2 {
	} else {
	}

	if cond1 {
	} else if cond2 {
	} else if cond3 {
	}

	if cond1 {
	} else if cond2 {
		if cond3 {
		}

		if cond1 {
		} else if cond2 {
		} else if cond3 {
		} else {
		}
	} else {
		if cond1 {
		} else if cond2 {
		} else {
		}
	}
}

func headInitializer(cond2, cond3 bool) {
	if x := 1; x > 0 {
	} else if cond2 {
	} else if cond3 {
	} else {
	}
}

func noWarnings(cond1, cond2 bool) {
	if cond1 {
	}

	if cond1 {
	} else {
	}

	if cond1 {
	} else if cond2 {
	}

	if true {
	} else if false {
	} else if x := 1; x > 0 {
	} else {
	}

	if x := 1; x > 0 {
	} else if false {
	} else {
	}
}
`
	diagnostics := runSyntaxStyleRule(t, "if-else-chain", input)
	requireRangePrefixes(
		t,
		input,
		diagnostics,
		"if-else-chain",
		"if",
		[]string{
			"if cond1 {\n\t} else if cond2 {\n\t} else {",
			"if cond1 {\n\t} else if cond2 {\n\t} else if cond3 {\n\t}\n",
			"if cond1 {\n\t} else if cond2 {\n\t\tif cond3",
			"if cond1 {\n\t\t} else if cond2 {\n\t\t} else if cond3",
			"if cond1 {\n\t\t} else if cond2 {\n\t\t} else {",
			"if cond2 {\n\t} else if cond3 {\n\t} else {\n\t}\n}",
		},
	)
}

func TestSingleCaseSwitchReportsSwitchesWithOneClause(t *testing.T) {
	t.Parallel()

	input := `package sample

func positives(x int, v any, a []string, ch chan string) int {
	switch x := v.(type) {
	case int:
		return x
	}

	switch v.(type) {
	default:
	}

	switch {
	default:
		for {
			break
		}
	}

	switch x {
	case 1:
		switch v.(type) {
		case int:
			break
		}
	}

	switch {
	case true:
		select {
		case <-ch:
			break
		}
	}

	switch x {
	case 0:
		go func() {
			for range a {
			}
		}()
		_ = func() {
			switch {
			default:
			}
		}
	}
	return 0
}

func negatives(x int, v any) {
	switch x {
	case 1:
	case 2:
	}

	switch x {
	default:
	case 1:
	}

	switch x {
	case 1, 2:
	}

	switch v.(type) {
	case int:
		println(v)
		break
	}

outer:
	for {
		switch x {
		case 0:
			for {
				break outer
			}
		}
	}
}
`
	diagnostics := runSyntaxStyleRule(t, "single-case-switch", input)
	wantKeys := []string{
		"single-case-switch",
		"default-only-switch",
		"default-only-switch",
		"single-case-switch",
		"single-case-switch",
		"single-case-switch",
		"default-only-switch",
	}
	if len(diagnostics) != len(wantKeys) {
		t.Fatalf("single-case-switch diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.MessageKey != wantKeys[index] ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != "switch" {
			t.Fatalf("single-case-switch diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if diagnostics[1].Message != "found switch with default case only" ||
		diagnostics[0].Message != "should rewrite switch statement to if statement" {
		t.Fatalf("single-case-switch messages = %#v", diagnostics[:2])
	}
}

func TestSwitchTrueReportsPredeclaredTrueTagsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

func warnings() {
	switch true {
	}

	switch true {
	case true && false:
		println("1")
	default:
		println("2")
	}

	switch x := 0; true {
	case x < 0:
	}

	switch /* tag */ true {
	}
}

func noWarnings(x int) {
	switch {
	}

	switch true := false; true {
	case 1 < 0:
	}

	switch (true) {
	}

	switch x > 0 {
	case true:
	}
}
`
	result := runOnePedanticRule(t, "switch-true", input)
	diagnostics := result.Files[0].Diagnostics
	requireRangePrefixes(
		t,
		input,
		diagnostics,
		"switch-true",
		"true",
		[]string{
			"true {\n\t}\n\n\tswitch true",
			"true {\n\tcase true",
			"true {\n\tcase x",
			"true {\n\t}\n}",
		},
	)
	for index, diagnostic := range diagnostics {
		if diagnostic.Message != "replace 'switch true {}' with 'switch {}'" ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Safety != rules.FixSafe {
			t.Fatalf("switch-true diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	for _, expected := range
		[]string{
			"\tswitch {\n\t}\n\n\tswitch {\n\tcase true && false",
			"switch x := 0; {",
			"switch /* tag */ {",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf("switch-true fixed source lacks %q:\n%s", expected, fixed)
		}
	}
	requireNoFindingsAfterFix(t, "switch-true", fixed)
}

func TestDereferencedNewReportsZeroValueAllocations(t *testing.T) {
	t.Parallel()

	input := `package sample

import "unsafe"

type point struct {
	x float64
	y float64
}

type myInt int

type myEface interface{}

func badNewExpressions() {
	_ = *new(bool)
	_ = *new(string)
	_ = *new(int)
	_ = *new(float64)
	_ = *new(int32)
	_ = *new(float32)
	_ = *new([]int)
	_ = *new(myInt)
	_ = *new(point)
	_ = *new([]*point)
	_ = *new((point))
	_ = *new([4][2]int)
	_ = *new(map[int]int)
	_ = *new(*int)
	_ = *new(interface{})
	_ = *new(myEface)
	_ = *new(complex128)
	_ = *new(unsafe.Pointer)
	_ = *new( /* zero */ int)
	_ = *new( /* zero */ point)
}

func shadowed() {
	nil := 0
	false := 1
	_ = *new([]int)
	_ = *new(bool)
	_, _ = nil, false
}

func generic[T any]() T {
	return *new(T)
}

type maker struct{}

func (maker) make(int) *int { return nil }

func fn(int) *int { return nil }

func noWarnings(x int, holder maker) {
	_ = *fn(0)
	_ = *holder.make(0)
	_ = *new(chan int)
	_ = *new(func())
	_ = new(int)
	var p *int
	_ = *p
	_ = x
}
`
	result := runOnePedanticRule(t, "dereferenced-new", input)
	want := []string{
		"*new(bool)",
		"*new(string)",
		"*new(int)",
		"*new(float64)",
		"*new(int32)",
		"*new(float32)",
		"*new([]int)",
		"*new(myInt)",
		"*new(point)",
		"*new([]*point)",
		"*new((point))",
		"*new([4][2]int)",
		"*new(map[int]int)",
		"*new(*int)",
		"*new(interface{})",
		"*new(myEface)",
		"*new(complex128)",
		"*new(unsafe.Pointer)",
		"*new( /* zero */ int)",
		"*new( /* zero */ point)",
		"*new([]int)",
		"*new(bool)",
	}
	assertRuleRanges(t, input, result, "dereferenced-new", "dereferenced-new", want)
	diagnostics := result.Files[0].Diagnostics
	replacements := []string{
		"false",
		`""`,
		"0",
		"0.0",
		"int32(0)",
		"float32(0.0)",
		"[]int(nil)",
		"myInt(0)",
		"point{}",
		"[]*point(nil)",
		"point{}",
		"[4][2]int{}",
		"map[int]int(nil)",
		"(*int)(nil)",
		"interface{}(nil)",
		"myEface(nil)",
		"complex128(0)",
		"unsafe.Pointer(nil)",
		"0",
		"point{}",
		"[]int(nil)",
		"false",
	}
	for index, diagnostic := range diagnostics {
		message := "replace `" + want[index] + "` with `" + replacements[index] + "`"
		if diagnostic.Message != message {
			t.Fatalf(
				"dereferenced-new diagnostic[%d].Message = %q, want %q",
				index,
				diagnostic.Message,
				message,
			)
		}
	}
	for index, diagnostic := range diagnostics {
		fixable := index == 8 || index == 10 || index == 11
		if fixable != (len(diagnostic.Fixes) == 1) {
			t.Fatalf("dereferenced-new fix[%d] = %#v", index, diagnostic)
		}
		withheld := index == 19
		if withheld != (len(diagnostic.WithheldFixes) == 1) {
			t.Fatalf("dereferenced-new withheld fix[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, fixableDiagnostics(diagnostics))
	for _, expected := range []string{"\t_ = point{}\n", "\t_ = [4][2]int{}\n"} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf("dereferenced-new fixed source lacks %q:\n%s", expected, fixed)
		}
	}
	after := runOnePedanticRule(t, "dereferenced-new", fixed)
	if len(after.Files[0].Diagnostics) != len(diagnostics) - 3 {
		t.Fatalf("dereferenced-new after fix = %#v", after.Files[0].Diagnostics)
	}
}

func TestRedundantDereferenceReportsImplicitDereferencesWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

type sampleStruct struct {
	field        int
	nestedStruct struct {
		nestedField int
	}
}

func (s *sampleStruct) method() {}

func (s sampleStruct) value() int { return s.field }

var (
	globalStruct = &sampleStruct{}
	globalArray  = &[5]int{}
)

var (
	_ = (*globalStruct).field
	_ = (*globalArray)[0]
)

type underlyingPtr *sampleStruct

type namedArrayPointer *[2]int

func positives(k *sampleStruct, a *[5]int, p underlyingPtr, xs **[2]int, ch chan *sampleStruct) {
	(*k).field = 5
	(*k).nestedStruct.nestedField = 6
	(*a)[2] = 3
	_ = (*p).field
	ptr2 := &p
	_ = (**ptr2).field
	_ = (**xs)[0]
	_ = (*k).value()
	_ = (*<-ch).field
	_ = (* /* deref */ k).field
}

type myInterface interface{ f() }

func negatives(v *sampleStruct, s []int, p underlyingPtr, n namedArrayPointer) {
	(*v).method()
	v.method()
	pt := struct{ x int }{}
	pt1 := &pt
	pt2 := &pt1
	_ = (*pt2).x
	var val myInterface
	ptrInterface := &val
	(*ptrInterface).f()
	_ = (*n)[0]
	_ = (*p).value()
	_ = s[0]
}

func generic[P *sampleStruct](p P) {
	_ = (*p).field
}
`
	result := runOnePedanticRule(t, "redundant-dereference", input)
	want := []string{
		"(*globalStruct).field",
		"(*globalArray)[0]",
		"(*k).field",
		"(*k).nestedStruct",
		"(*a)[2]",
		"(*p).field",
		"(**ptr2).field",
		"(**xs)[0]",
		"(*k).value",
		"(*<-ch).field",
		"(* /* deref */ k).field",
	}
	assertRuleRanges(t, input, result, "redundant-dereference", "redundant-dereference", want)
	diagnostics := result.Files[0].Diagnostics
	simplified := []string{
		"globalStruct.field",
		"globalArray[0]",
		"k.field",
		"k.nestedStruct",
		"a[2]",
		"p.field",
		"(*ptr2).field",
		"(*xs)[0]",
		"k.value",
		"(<-ch).field",
	}
	for index, expected := range simplified {
		message := "could simplify " + want[index] + " to " + expected
		if diagnostics[index].Message != message {
			t.Fatalf(
				"redundant-dereference diagnostic[%d].Message = %q, want %q",
				index,
				diagnostics[index].Message,
				message,
			)
		}
	}
	last := diagnostics[len(diagnostics) - 1]
	if len(last.Fixes) != 0 || len(last.WithheldFixes) != 1 {
		t.Fatalf("redundant-dereference commented diagnostic = %#v", last)
	}
	fixed := applyFirstFixes(t, input, diagnostics[:len(diagnostics) - 1])
	fixed = strings.Replace(fixed, "(* /* deref */ k).field", "k.field", 1)
	fixed = strings.Replace(fixed, "_ = (*ptr2).field", "_ = ptr2", 1)
	fixed = strings.Replace(fixed, "_ = (*xs)[0]", "_ = xs", 1)
	requireNoFindingsAfterFix(t, "redundant-dereference", fixed)
}

func TestDereferencedNewFixesOnlyNonConstantAddressFreeZeroValues(t *testing.T) {
	t.Parallel()

	input := `package sample

type point struct{ x int }

func (p *point) set() {}

func (p point) get() int { return p.x }

func uses(n int, s []int, n64 int64, m map[point]int) {
	if p := *new(point); p.x == 0 {
	}
	for p := *new(point); p.x < 1; p.x++ {
	}
	switch *new(point) {
	case point{}:
	}
	_ = func() point {
		return *new(point)
	}
	for _, c := range *new([2]point) {
		_ = c
	}
	switch v := any(*new(point)).(type) {
	case point:
		_ = v
	}
	_ = (*new(point)).get()
	_ = *new(float64) + 0.1 + 0.2
	_ = *new(uint) - 1
	_ = n64 / int64(*new(int))
	_ = n / *new(int)
	_ = &*new(point)
	(*new(point)).set()
	(*new(point)).x = 1
	(*new([2]int))[0]++
	for (*new(point)).x = range s {
	}
	m[*new(point)] = 1
	_ = (*new([4]int))[1:]
	_ = len(*new([4]int))
	_ = cap(*new([4]int))
	_ = len([]point{*new(point)})
}
`
	result := runOnePedanticRule(t, "dereferenced-new", input)
	diagnostics := result.Files[0].Diagnostics
	fixes := []string{
		"(point{})",
		"(point{})",
		"(point{})",
		"point{}",
		"([2]point{})",
		"(point{})",
		"point{}",
		"",
		"",
		"",
		"",
		"",
		"",
		"",
		"",
		"",
		"point{}",
		"",
		"",
		"",
		"",
	}
	if len(diagnostics) != len(fixes) {
		t.Fatalf("dereferenced-new diagnostics = %#v", diagnostics)
	}
	for index, want := range fixes {
		diagnostic := diagnostics[index]
		got := ""
		if len(diagnostic.Fixes) == 1 {
			got = diagnostic.Fixes[0].Edits[0].NewText
		}
		if got != want || len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf(
				"dereferenced-new fix[%d] = %q (%#v), want %q",
				index,
				got,
				diagnostic,
				want,
			)
		}
	}
	fixed := applyFirstFixes(t, input, fixableDiagnostics(diagnostics))
	after := runOnePedanticRule(t, "dereferenced-new", fixed)
	if len(after.Files[0].Diagnostics) != 13 {
		t.Fatalf("dereferenced-new after fix = %#v\n%s", after.Files[0].Diagnostics, fixed)
	}
}

func TestDereferencedNewSkipsNewOfAnExpression(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/newexpr\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc value(x int) int {\n\treturn *new(x) + *new(int)\n}\n",
	)
	result := runRulesInDirectory(t, root, "dereferenced-new")
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "replace `*new(int)` with `0`" {
		t.Fatalf("dereferenced-new on new(expr) = %#v", result)
	}
}

func TestGocriticStyleRulesRejectWrongNodesAndContexts(t *testing.T) {
	t.Parallel()

	typed := []rules.TypesRule{
		rules.NewVerboseAssignmentRule().(rules.TypesRule),
		rules.NewSwitchTrueRule().(rules.TypesRule),
		rules.NewDereferencedNewRule().(rules.TypesRule),
		rules.NewRedundantDereferenceRule().(rules.TypesRule),
	}
	for _, rule := range typed {
		if findings, err := rule.RunTypes(nil, &ast.BadExpr{});
			err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %v, %v", rule.Metadata().ID, findings, err)
		}
	}
	syntax := []rules.SyntaxRule{
		rules.NewNestedElseIfRule().(rules.SyntaxRule),
		rules.NewIfElseChainRule().(rules.SyntaxRule),
		rules.NewSingleCaseSwitchRule().(rules.SyntaxRule),
	}
	for _, rule := range syntax {
		if findings, err := rule.RunSyntax(nil, &ast.BadStmt{});
			err == nil || findings != nil {
			t.Fatalf("%s RunSyntax(bad) = %v, %v", rule.Metadata().ID, findings, err)
		}
	}
}
