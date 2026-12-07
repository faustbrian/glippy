package rulecatalog_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestSingleCaseSelectReportsSendsAndReceivesWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"time"
)

func receive(ch chan int, d time.Duration) int {
	select {
	case v := <-ch:
		fmt.Println(v) // keep
	}
	var w int
	select {
	case w = <-ch:
	}
	select {
	case got, ok := <-ch:
		_, _ = got, ok
	}
	select {
	case ch <- w:
		// trailing
	}
	select { case <-ch: fmt.Println("one line") }
	select {
	case (<-ch): /* block */ fmt.Println("block comment")
	}
	select {
	case <-ch:
		for {
			break
		}
		switch {
		case w > 0:
			break
		}
		func() {
			for range 1 {
				break
			}
		}()
	}
	select {
	case at := <-time.After(d):
		fmt.Println(at)
	}
	select {
	case <-time.Tick(d):
	}
	return w
}
`
	assertSelectDiagnostics(
		t,
		"single-case-select",
		input,
		[]string{
			"9:single-case-select:fix",
			"14:single-case-select:fix",
			"17:single-case-select:fix",
			"21:single-case-select:fix",
			"25:single-case-select:fix",
			"26:single-case-select:fix",
			"29:single-case-select:fix",
			"44:single-case-select:fix",
			"48:single-case-select:fix",
		},
	)
	want := `package sample

import (
	"fmt"
	"time"
)

func receive(ch chan int, d time.Duration) int {
	v := <-ch
	fmt.Println(v) // keep
	var w int
	w = <-ch
	got, ok := <-ch
	_, _ = got, ok
	ch <- w
	// trailing
	<-ch
	fmt.Println("one line")
	(<-ch)
	/* block */
	fmt.Println("block comment")
	<-ch
	for {
		break
	}
	switch {
	case w > 0:
		break
	}
	func() {
		for range 1 {
			break
		}
	}()
	at := <-time.After(d)
	fmt.Println(at)
	<-time.Tick(d)
	return w
}
`
	assertSelectFixes(t, "single-case-select", "use-plain-channel-operation", input, want)
}

func TestSingleCaseSelectWithholdsFixesThatChangeBehaviourOrCompilation(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

var counter int

func labeled(ch chan int) {
loop:
	select {
	case <-ch:
		break loop
	}
}

func breaks(ch chan int) {
	select {
	case v := <-ch:
		if v > 0 {
			break
		}
		fmt.Println(v)
	}
}

func clashes(ch chan int) {
	x := 1
	select {
	case x := <-ch:
		_ = x
	}
	_ = x
	select {
	case y := <-ch:
		_ = y
	}
	y := 2
	_ = y
}

func captures(ch chan int, outer int) {
	if outer > 0 {
		select {
		case outer := <-ch:
			_ = outer
		}
		fmt.Println(outer)
	}
	select {
	case counter := <-ch:
		_ = counter
	}
	counter++
}

func siblings(ch chan int) {
	select {
	case v := <-ch:
		_ = v
	}
	select {
	case v, ok := <-ch:
		_, _ = v, ok
	}
}

func labeledSiblings(ch chan int) {
first:
	select {
	case v := <-ch:
		_ = v
		break first
	}
	select {
	case v := <-ch:
		_ = v
	}
}

func jumps(ch chan int) {
	goto done
	select {
	case v := <-ch:
		_ = v
	}
done:
	fmt.Println()
}

func nested(ch chan int) {
	select {
	case <-ch:
		select {
		case ch <- 1:
		}
	}
}

func results(errs chan error, ready bool) (err error) {
	if ready {
		select {
		case err := <-errs:
			fmt.Println(err)
		}
		return
	}
	run := func() (count int) {
		if ready {
			select {
			case count := <-make(chan int):
				_ = count
			}
			return
		}
		return 0
	}
	_ = run
	return nil
}

func targets(ch chan int, m map[string]int, key func() string, item *record) {
	select {
	case m[key()] = <-ch:
	}
	select {
	case item.value = <-ch:
	}
}

type record struct {
	value int
}

func sameLine(ch chan int) {
	select {
	case <-ch:
		fmt.Println("got") // note
	}; fmt.Println("after")
	select {
	case <-ch:
		fmt.Println("got") // note
	} // after
}
`
	assertSelectDiagnostics(
		t,
		"single-case-select",
		input,
		[]string{
			"9:single-case-select:none",
			"16:single-case-select:none",
			"27:single-case-select:none",
			"32:single-case-select:none",
			"42:single-case-select:none",
			"48:single-case-select:none",
			"56:single-case-select:fix",
			"60:single-case-select:none",
			"68:single-case-select:none",
			"73:single-case-select:none",
			"81:single-case-select:none",
			"90:single-case-select:none",
			"92:single-case-select:fix",
			"100:single-case-select:none",
			"108:single-case-select:none",
			"121:single-case-select:none",
			"124:single-case-select:none",
			"134:single-case-select:none",
			"138:single-case-select:fix",
		},
	)
}

func TestSingleCaseSelectFixesMoveDeclarationsThatCannotClash(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type record struct {
	value int
}

func moved(ch chan int, outer int, item record) {
	if outer > 0 {
		select {
		case value := <-ch:
			fmt.Println(value)
		}
		{
			value := "inner"
			fmt.Println(value)
		}
		fmt.Println(item.value)
	}
	goto done
done:
	select {
	case <-ch:
	}
	fmt.Println()
}
`
	want := `package sample

import "fmt"

type record struct {
	value int
}

func moved(ch chan int, outer int, item record) {
	if outer > 0 {
		value := <-ch
		fmt.Println(value)
		{
			value := "inner"
			fmt.Println(value)
		}
		fmt.Println(item.value)
	}
	goto done
done:
	select {
	case <-ch:
	}
	fmt.Println()
}
`
	assertSelectDiagnostics(
		t,
		"single-case-select",
		input,
		[]string{"11:single-case-select:fix", "23:single-case-select:none"},
	)
	assertSelectFixes(t, "single-case-select", "use-plain-channel-operation", input, want)
}

func TestSingleCaseSelectWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(ch chan int) {
	select { // why
	case <-ch:
	}
	select {
	case /* which */ ch <- 1:
	}
}
`
	result := runOnePedanticRule(t, "single-case-select", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("single-case-select comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "use-plain-channel-operation" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf(
				"single-case-select comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestSingleCaseSelectReportsForRangeLoopsWithoutFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func plain(ch chan int) {
	for {
		select {
		case <-ch:
		}
	}
}

func declared(ch chan int) {
	for {
		select {
		case v := <-ch:
			_ = v
		}
	}
}

func assigned(ch chan int, v int) {
	for {
		select {
		case v = <-ch:
			_ = v
		}
	}
}

func labeled(ch chan int) {
outer:
	for {
		select {
		case <-ch:
			break outer
		}
	}
}

func pair(ch chan int) {
	for {
		select {
		case v, ok := <-ch:
			_, _ = v, ok
		}
	}
}

func called(get func() chan int) {
	for {
		select {
		case <-get():
		}
	}
}

func received(chans chan chan int) {
	for {
		select {
		case <-<-chans:
		}
	}
}

func sends(ch chan int) {
	for {
		select {
		case ch <- 1:
		}
	}
}

func conditional(ch chan int, ready bool) {
	for ready {
		select {
		case <-ch:
		}
	}
}

func busy(ch chan int) {
	for {
		_ = 1
		select {
		case <-ch:
		}
	}
}

func other(ch chan int) {
	for {
		<-ch
	}
}

func choices(ch, other chan int) {
	for {
		select {
		case <-ch:
		case <-other:
		}
	}
}

func sleeps(d time.Duration) {
	for {
		select {
		case <-time.After(d):
		}
	}
}
`
	assertSelectDiagnostics(
		t,
		"single-case-select",
		input,
		[]string{
			"6:for-select-range:none",
			"14:for-select-range:none",
			"23:for-select-range:none",
			"33:for-select-range:none",
			"43:single-case-select:fix",
			"52:single-case-select:fix",
			"60:single-case-select:fix",
			"68:single-case-select:fix",
			"76:single-case-select:fix",
			"85:single-case-select:fix",
		},
	)
}

func TestSingleCaseSelectOuterFixIgnoresSelectsOwnedByRangeLoops(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(ch chan int, done chan struct{}) {
	select {
	case <-done:
		for {
			select {
			case <-ch:
			}
		}
	}
}
`
	want := `package sample

func run(ch chan int, done chan struct{}) {
	<-done
	for {
		select {
		case <-ch:
		}
	}
}
`
	assertSelectDiagnostics(
		t,
		"single-case-select",
		input,
		[]string{"4:single-case-select:fix", "6:for-select-range:none"},
	)
	assertSelectFixes(t, "single-case-select", "use-plain-channel-operation", input, want)
}

func TestSingleCaseSelectIgnoresSelectsWithDefaultsOrSeveralCases(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(ch, other chan int) {
	select {}
	select {
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case <-ch:
	case <-other:
	}
	switch {
	case true:
		<-ch
	}
}
`
	assertSelectDiagnostics(t, "single-case-select", input, nil)
}

func TestSingleCaseSelectMetadata(t *testing.T) {
	t.Parallel()

	assertSelectRuleMetadata(t, "single-case-select", "use-plain-channel-operation")
}

func TestSingleCaseSelectRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewSingleCaseSelectRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkSingleCaseSelectPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"single-case-select",
		"package sample\nfunc run(ch chan int) {\n\tselect {\n\tcase <-ch:\n\t}\n}\n",
	)
}

// assertSelectDiagnostics checks each diagnostic as line:message key:fix
// state, where the fix state is fix, withheld, or none.
func assertSelectDiagnostics(t *testing.T, ruleID, input string, want []string) {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, input)
	if len(result.Files) != 1 {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	got := make([]string, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		state := "none"
		if len(diagnostic.Fixes) != 0 {
			state = "fix"
		} else if len(diagnostic.WithheldFixes) != 0 {
			state = "withheld"
		}
		if diagnostic.RuleID != ruleID {
			t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
		}
		line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
		got = append(got, fmt.Sprintf("%d:%s:%s", line, diagnostic.MessageKey, state))
	}
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s diagnostics = %q, want %q", ruleID, got, want)
	}
}

// assertSelectFixes applies every offered fix, checks the formatted result,
// and checks that it type-checks and reports nothing more to fix.
func assertSelectFixes(t *testing.T, ruleID, fixName, input, want string) {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, input)
	applied := applySelectFixes(t, result, fixName)
	if applied != want {
		t.Fatalf("%s fixed source = %q, want %q", ruleID, applied, want)
	}
	second := runOnePedanticRule(t, ruleID, applied)
	for _, diagnostic := range second.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 {
			t.Fatalf("%s fixed source still has a fix: %#v", ruleID, diagnostic)
		}
	}
}

func applySelectFixes(t *testing.T, result analysis.PackageResult, fixName string) string {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("fixture source is missing")
	}
	selections := make([]fixengine.Selection, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 {
			selections = append(
				selections,
				fixengine.Selection{Diagnostic: diagnostic, FixName: fixName},
			)
		}
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
			PackageNames: result.Files[0].ImportNames,
			DotImportExports: result.Files[0].DotImportExports,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != len(selections) || len(applied.Rejected) != 0 {
		t.Fatalf("applied fixes = %#v", applied)
	}
	return string(applied.Bytes)
}

func assertSelectRuleMetadata(t *testing.T, ruleID, fixName string) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 %s selection = %#v, %v", ruleID, older, err)
	}
	metadata, found := registry.Metadata(ruleID)
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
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
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != fixName ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S10") {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
}
