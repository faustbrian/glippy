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
	//lint:ignore SA9999,QF1001 no Glippy rule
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

func TestStaticcheckLineIgnoreFollowsCommentMapAssociation(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() {
	call(
		1,
	) //lint:ignore S1000 trails a multi-line call
	first()
	//lint:ignore S1004 followed by a blank line

	second()
	//lint:ignore	S1000 a tab is not a separator
	//lint:ignore  S1000 two spaces give an empty check list
	third()
}
`
	index, problems := suppressions.Parse(
		loadFile(t, input),
		suppressions.ParseOptions{
			KnownRules: []string{"single-case-select", "compare-for-equal"},
		},
	)
	if len(problems) != 0 {
		t.Fatalf("Parse() problems = %#v", problems)
	}
	var got []string
	for _, directive := range index.Directives() {
		got = append(
			got,
			directive.RuleID + " " + input[directive.Target.Start:directive.Target.End],
		)
	}
	want := []string{"single-case-select \tcall(", "compare-for-equal \tfirst()"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Directives() = %#v, want %#v", got, want)
	}
}

func TestStaticcheckGlobsMatchRegisteredRulesAndAreNeverUnused(t *testing.T) {
	t.Parallel()

	input := `//lint:file-ignore SA4000 owns nothing here
package sample

func run() {
	//lint:ignore SA40* broad waiver
	first()
	//lint:ignore S1000,S1004 may match a finding Glippy cannot see
	second()
	//glippy:ignore compare-for-equal -- a Glippy directive is still reported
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
		[]rules.Diagnostic{diagnostic(file, "double-negation", rangeOf(input, "first()"))},
	)
	if len(application.Suppressed) != 1 ||
		application.Suppressed[0].Directive.Reason != "broad waiver" ||
		len(application.Diagnostics) != 0 ||
		len(application.Unused) != 1 ||
		application.Unused[0].Reason != "a Glippy directive is still reported" {
		t.Fatalf("Apply() = %#v", application)
	}
}

func TestReportUnusedStaticcheckIsOptIn(t *testing.T) {
	t.Parallel()

	input := `//lint:file-ignore SA4000 owns the finding before the line directive
package sample

func run() {
	//lint:ignore SA40*,S1004 owns the double negation
	first()
	//lint:ignore S1000,S1004 owns nothing
	second()
	//lint:ignore S1000 maps only to an unselected rule
	third()
	//lint:ignore SA4000 owns the finding the file directive suppresses
	fourth()
}
`
	file := loadFile(t, input)
	parse := func(report bool) suppressions.Index {
		index, problems := suppressions.Parse(
			file,
			suppressions.ParseOptions{
				KnownRules: []string{
					"identical-operands",
					"double-negation",
					"single-case-select",
					"compare-for-equal",
				},
				ReportUnusedStaticcheck: report,
				SelectedRules: []string{
					"identical-operands",
					"double-negation",
					"compare-for-equal",
				},
			},
		)
		if len(problems) != 0 {
			t.Fatalf("Parse() problems = %#v", problems)
		}
		return index
	}
	diagnostics := []rules.Diagnostic{
		diagnostic(file, "double-negation", rangeOf(input, "first()")),
		diagnostic(file, "identical-operands", rangeOf(input, "fourth()")),
	}
	if unused := parse(false).Apply(diagnostics).Unused; len(unused) != 0 {
		t.Fatalf("default unused = %#v", unused)
	}
	var reasons []string
	for _, directive := range parse(true).Apply(diagnostics).Unused {
		reasons = append(reasons, directive.Reason)
	}
	if !reflect.DeepEqual(reasons, []string{"owns nothing"}) {
		t.Fatalf("opted-in unused = %#v", reasons)
	}
	// Nil selects every known rule.
	index, _ := suppressions.Parse(
		file,
		suppressions.ParseOptions{
			KnownRules: []string{"single-case-select"},
			ReportUnusedStaticcheck: true,
		},
	)
	if unused := index.Apply(nil).Unused;
		len(unused) != 2 ||
			unused[0].Reason != "owns nothing" ||
			unused[1].Reason != "maps only to an unselected rule" {
		t.Fatalf("nil selection unused = %#v", unused)
	}
}

func TestReportUnusedStaticcheckNamesASelectedRule(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\t//lint:ignore SA4006 owns nothing\n\tfirst()\n}\n"
	index, problems := suppressions.Parse(
		loadFile(t, input),
		suppressions.ParseOptions{
			KnownRules: []string{"ineffective-assignment", "overwritten-error"},
			ReportUnusedStaticcheck: true,
			SelectedRules: []string{"overwritten-error"},
		},
	)
	unused := index.Apply(nil).Unused
	if len(problems) != 0 || len(unused) != 1 || unused[0].RuleID != "overwritten-error" {
		t.Fatalf("unused = %#v, problems = %#v", unused, problems)
	}
}
