package suppressions_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/suppressions"
)

func TestParseHonorsStaticcheckDirectives(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() {
	//lint:ignore S1000 one case is enough here
	// a following explanation
	first()
	second() //lint:ignore sa4000,S1004 trailing waiver
	third()
	//lint:ignore SA9999,ST1003 no Glippy rule
	fourth()
	//lint:ignore SA4013
	fifth()
}

//lint:file-ignore U1000 kept for reflection
//lint:ignore-all S1000 not a directive
//lint:ignorance S1000 not a directive
`
	file := loadFile(t, input)
	index, problems := suppressions.Parse(
		file,
		suppressions.ParseOptions{
			KnownRules: []string{
				"single-case-select",
				"identical-operands",
				"compare-for-equal",
				"unused-identifier",
				"double-negation",
			},
			RequireReason: true,
		},
	)
	if len(problems) != 1 ||
		problems[0].Kind != suppressions.ProblemMalformed ||
		problems[0].Range != rangeOf(input, "//lint:ignore SA4013") ||
		problems[0].Message !=
			"staticcheck //lint:ignore directive requires a check list and a reason" {
		t.Fatalf("Parse() problems = %#v", problems)
	}
	type scoped struct {
		scope suppressions.Scope
		ruleID string
		target string
		reason string
	}
	var got []scoped
	for _, directive := range index.Directives() {
		got = append(
			got,
			scoped{
				directive.Scope,
				directive.RuleID,
				input[directive.Target.Start:directive.Target.End],
				directive.Reason,
			},
		)
	}
	want := []scoped{
		{
			suppressions.ScopeNextLine,
			"single-case-select",
			"\tfirst()",
			"one case is enough here",
		},
		{
			suppressions.ScopeLine,
			"compare-for-equal",
			"\tsecond() //lint:ignore sa4000,S1004 trailing waiver",
			"trailing waiver",
		},
		{
			suppressions.ScopeLine,
			"identical-operands",
			"\tsecond() //lint:ignore sa4000,S1004 trailing waiver",
			"trailing waiver",
		},
		{suppressions.ScopeFile, "unused-identifier", input, "kept for reflection"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Directives() = %#v, want %#v", got, want)
	}
}

func TestStaticcheckGlobsMatchRegisteredRulesAndReportUnusedOnce(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() {
	//lint:ignore SA40* broad waiver
	first()
	//lint:ignore SA40* unused waiver
	second()
	//lint:ignore S1000,S1004 also unused
	third()
}
`
	file := loadFile(t, input)
	index, problems := suppressions.Parse(
		file,
		suppressions.ParseOptions{
			KnownRules: []string{
				"identical-operands",
				"double-negation",
				"single-case-select",
				"compare-for-equal",
			},
		},
	)
	if len(problems) != 0 {
		t.Fatalf("Parse() problems = %#v", problems)
	}
	var ruleIDs []string
	for _, directive := range index.Directives() {
		if directive.Reason == "broad waiver" {
			ruleIDs = append(ruleIDs, directive.RuleID)
		}
	}
	// SA4001 and the other SA40 checks have rules that are not registered.
	if !reflect.DeepEqual(ruleIDs, []string{"double-negation", "identical-operands"}) {
		t.Fatalf("SA40* rules = %#v", ruleIDs)
	}
	application := index.Apply(
		[]rules.Diagnostic{
			diagnostic(file, "double-negation", rangeOf(input, "first()")),
			diagnostic(file, "identical-operands", rangeOf(input, "third()")),
		},
	)
	if len(application.Suppressed) != 1 ||
		application.Suppressed[0].Directive.Reason != "broad waiver" ||
		len(application.Diagnostics) != 1 ||
		application.Diagnostics[0].RuleID != "identical-operands" {
		t.Fatalf("Apply() = %#v", application)
	}
	var unused []string
	for _, directive := range application.Unused {
		unused = append(unused, directive.Reason)
	}
	// The used comment is not reported although identical-operands did not
	// match there; each unused comment is reported once.
	if !reflect.DeepEqual(unused, []string{"unused waiver", "also unused"}) {
		t.Fatalf("Apply() unused = %#v", unused)
	}
}

func TestStaticcheckRulesReturnsAnIndependentCopy(t *testing.T) {
	t.Parallel()

	first := suppressions.StaticcheckRules()
	first["S1000"][0] = "changed"
	delete(first, "U1000")
	second := suppressions.StaticcheckRules()
	if second["S1000"][0] != "single-case-select" || len(second["U1000"]) != 1 {
		t.Fatalf("StaticcheckRules() shares state: %#v", second)
	}
}

func TestStaticcheckLineIgnoreAtEndOfFileOwnsNothing(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n//lint:ignore S1000 nothing follows\n// only comments\n"
	index, problems := suppressions.Parse(
		loadFile(t, input),
		suppressions.ParseOptions{KnownRules: []string{"single-case-select"}},
	)
	directives := index.Directives()
	if len(problems) != 0 ||
		len(directives) != 1 ||
		directives[0].Target.Start != len(input) ||
		directives[0].Target.End != len(input) {
		t.Fatalf("Parse() = %#v, %#v", directives, problems)
	}
}

func TestStaticcheckDirectivesFollowSelectionAndQuietU1000(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() {
	//lint:ignore S1000,SA4000 single-case-select is not selected
	first()
	//lint:ignore u1000,S1004 Staticcheck never reports U1000 ignores
	second()
}
`
	file := loadFile(t, input)
	index, problems := suppressions.Parse(
		file,
		suppressions.ParseOptions{
			KnownRules: []string{
				"single-case-select",
				"identical-operands",
				"compare-for-equal",
				"unused-identifier",
			},
			SelectedRules: []string{
				"identical-operands",
				"compare-for-equal",
				"unused-identifier",
				"unregistered-rule",
			},
		},
	)
	if len(problems) != 0 {
		t.Fatalf("Parse() problems = %#v", problems)
	}
	var ruleIDs []string
	for _, directive := range index.Directives() {
		ruleIDs = append(ruleIDs, directive.RuleID)
	}
	if !reflect.DeepEqual(
		ruleIDs,
		[]string{"identical-operands", "compare-for-equal", "unused-identifier"},
	) {
		t.Fatalf("Directives() rules = %#v", ruleIDs)
	}
	application := index.Apply(nil)
	if len(application.Unused) != 1 ||
		application.Unused[0].Reason != "single-case-select is not selected" {
		t.Fatalf("Apply() unused = %#v", application.Unused)
	}
}
