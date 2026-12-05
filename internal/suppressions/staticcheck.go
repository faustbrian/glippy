package suppressions

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

// staticcheckRules maps each Staticcheck check to the Glippy rules that
// report the same defect at the same position, whether narrower or broader,
// so //lint:ignore and //lint:file-ignore directives written for Staticcheck
// suppress the same findings in Glippy.
var staticcheckRules = map[string][]string{
	"S1000": {"single-case-select"},
	"S1001": {"manual-copy-loop"},
	"S1002": {"redundant-bool-comparison"},
	"S1003": {"index-for-contains"},
	"S1004": {"compare-for-equal"},
	"S1005": {"needless-blank-identifier"},
	"S1006": {"for-true-loop"},
	"S1007": {"escaped-regexp-literal"},
	"S1008": {"if-return-condition"},
	"S1009": {"redundant-nil-check"},
	"S1011": {"manual-append-loop"},
	"S1012": {"time-since"},
	"S1016": {"struct-literal-conversion"},
	"S1017": {"manual-trim"},
	"S1018": {"manual-slide-loop"},
	"S1019": {"redundant-make-argument"},
	"S1020": {"redundant-assertion-nil-check"},
	"S1021": {"split-declaration-assignment"},
	"S1023": {"redundant-jump"},
	"S1024": {"time-until"},
	"S1025": {"unnecessary-sprintf"},
	"S1028": {"errors-new-sprintf"},
	"S1030": {"buffer-string-conversion"},
	"S1031": {"redundant-range-guard"},
	"S1032": {"sort-wrapper-call"},
	"S1033": {"redundant-delete-guard"},
	"S1034": {"type-switch-reassertion"},
	"S1035": {"redundant-canonical-header-key"},
	"S1036": {"redundant-map-access-guard"},
	"S1037": {"elaborate-sleep"},
	"S1038": {"print-of-sprintf"},
	"S1040": {"redundant-type-assertion"},
	"SA1000": {"invalid-regexp"},
	"SA1001": {"invalid-template"},
	"SA1002": {"invalid-time-parse-layout"},
	"SA1003": {"invalid-binary-write"},
	"SA1004": {"time-duration-unit"},
	"SA1005": {"exec-command-shell-string"},
	"SA1007": {"invalid-url"},
	"SA1008": {"http-canonical-header-key"},
	"SA1010": {"zero-regexp-match-limit"},
	"SA1011": {"invalid-utf8-cutset"},
	"SA1012": {"nil-context"},
	"SA1013": {"swapped-seek-arguments"},
	"SA1016": {"uncatchable-signal"},
	"SA1018": {"zero-replace-count"},
	"SA1020": {"invalid-listen-address"},
	"SA1021": {"net-ip-bytes-equal"},
	"SA1023": {"writer-modifies-buffer"},
	"SA1024": {"exact-suffix-as-cutset"},
	"SA1025": {"timer-reset-result"},
	"SA1026": {"unsupported-marshal"},
	"SA1028": {"non-slice-sort"},
	"SA1029": {"context-key"},
	"SA1030": {"invalid-strconv-argument"},
	"SA1031": {"overlapping-encoder-slices"},
	"SA1032": {"errors-is-arguments"},
	"SA2000": {"waitgroup-misuse"},
	"SA2002": {"goroutine-test-termination"},
	"SA2003": {"deferred-lock"},
	"SA3001": {"benchmark-n-assignment"},
	"SA4000": {"identical-operands"},
	"SA4001": {"ineffective-copy"},
	"SA4003": {"impossible-comparison"},
	"SA4005": {"ineffective-value-receiver-assignment"},
	"SA4006": {"ineffective-assignment", "overwritten-error"},
	"SA4008": {"loop-condition-unchanged"},
	"SA4009": {"overwritten-parameter"},
	"SA4010": {"ignored-append-result"},
	"SA4011": {"ineffective-break"},
	"SA4012": {"nan-comparison"},
	"SA4013": {"double-negation"},
	"SA4014": {"duplicate-condition"},
	"SA4015": {"pointless-integer-rounding"},
	"SA4017": {"discarded-pure-result"},
	"SA4018": {"self-assignment"},
	"SA4023": {"impossible-interface-nil-comparison"},
	"SA4024": {"tautological-comparison"},
	"SA4028": {"tautological-comparison"},
	"SA4030": {"invalid-random-bound"},
	"SA4032": {"impossible-platform-comparison"},
	"SA5000": {"nil-map-write"},
	"SA5001": {"defer-before-error-check", "http-response-before-error"},
	"SA5003": {"defer-in-infinite-loop"},
	"SA5004": {"busy-select-loop"},
	"SA5005": {"finalizer-captures-object"},
	"SA5007": {"infinite-recursion"},
	"SA6000": {"regexp-compile-in-loop"},
	"SA6002": {"sync-pool-non-pointer"},
	"SA6003": {"string-range-rune-conversion"},
	"SA6006": {"inefficient-io-string-write"},
	"SA9001": {"defer-in-loop"},
	"SA9002": {"non-octal-file-mode"},
	"SA9004": {"partially-typed-const-group"},
	"SA9007": {"dangerous-remove-all"},
	"SA9008": {"failed-type-assertion-value"},
	"SA9010": {"deferred-function-not-called"},
	"ST1008": {"error-not-last-result"},
	"ST1011": {"duration-unit-suffix"},
	"ST1013": {"http-status-literal"},
	"ST1018": {"invisible-character-literal"},
	"U1000": {"unused-identifier"},
}

// StaticcheckRules returns an independent copy of the Staticcheck check to
// Glippy rule mapping that staticcheck directives use.
func StaticcheckRules() map[string][]string {
	result := make(map[string][]string, len(staticcheckRules))
	for check, ruleIDs := range staticcheckRules {
		result[check] = slices.Clone(ruleIDs)
	}
	return result
}

// staticcheckDirective returns the command and arguments of a Staticcheck
// ignore directive comment, split on single spaces as Staticcheck splits
// them.
func staticcheckDirective(raw string) (string, []string, bool) {
	rest, found := strings.CutPrefix(raw, "//lint:")
	if !found {
		return "", nil, false
	}
	fields := strings.Split(rest, " ")
	if fields[0] != "ignore" && fields[0] != "file-ignore" {
		return "", nil, false
	}
	return fields[0], fields[1:], true
}

// staticcheckRuleIDs returns the registered Glippy rules that a comma-separated
// Staticcheck check list names. Checks may be glob patterns such as SA4* and
// match case-insensitively, as in Staticcheck; checks without a Glippy rule
// are skipped.
func staticcheckRuleIDs(list string, known map[string]struct{}) []string {
	selected := make(map[string]struct{})
	for _, pattern := range strings.Split(list, ",") {
		pattern = strings.ToLower(pattern)
		for check, ruleIDs := range staticcheckRules {
			if matched, _ := filepath.Match(pattern, strings.ToLower(check)); !matched {
				continue
			}
			for _, ruleID := range ruleIDs {
				if _, registered := known[ruleID]; registered {
					selected[ruleID] = struct{}{}
				}
			}
		}
	}
	result := make([]string, 0, len(selected))
	for ruleID := range selected {
		result = append(result, ruleID)
	}
	slices.Sort(result)
	return result
}

// staticcheckNodeLines maps the start offset of each comment to the start
// offset of the syntax node it annotates, as Staticcheck associates
// directives through ast.CommentMap.
func staticcheckNodeLines(file *source.File) map[int]int {
	starts := make(map[int]int)
	// A source file that does not parse has no comment map and produces no
	// rule diagnostics, so its directives have nothing to suppress.
	_ = file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			for node, groups := range
				ast.NewCommentMap(fileSet, syntax, syntax.Comments) {
				nodeStart := fileSet.Position(node.Pos()).Offset
				for _, group := range groups {
					for _, comment := range group.List {
						if strings.HasPrefix(comment.Text, "//lint:") {
							starts[fileSet.
								Position(comment.Pos()).
								Offset] = nodeStart
						}
					}
				}
			}
			return nil
		},
	)
	return starts
}

// markReportableStaticcheck marks the directives of each Staticcheck comment
// that maps to at least one selected rule, as Staticcheck reports an
// unmatched ignore only for an enabled check. Nil selects every rule.
func markReportableStaticcheck(directives []Directive, selected []string) {
	reportable := make(map[source.Range]bool)
	for _, directive := range directives {
		if selected == nil || slices.Contains(selected, directive.RuleID) {
			reportable[directive.Range] = true
		}
	}
	for index := range directives {
		directives[index].reportUnused = reportable[directives[index].Range]
	}
}

// parseStaticcheckDirectives converts //lint:ignore and //lint:file-ignore
// comments into Glippy directives. A line ignore owns the line on which the
// syntax node it annotates starts, as in Staticcheck; a file ignore owns the
// whole file wherever it appears. They are reported as unused only when
// ParseOptions.ReportUnusedStaticcheck asks for it: a Glippy rule may be
// narrower than its check, so a waiver Staticcheck still needs can own
// nothing in Glippy while Staticcheck still runs.
func parseStaticcheckDirectives(
	file *source.File,
	known map[string]struct{},
) ([]Directive, []Problem) {
	input := file.Bytes()
	directives := make([]Directive, 0)
	problems := make([]Problem, 0)
	var nodeStarts map[int]int
	for _, comment := range file.Comments() {
		command, arguments, found := staticcheckDirective(comment.Raw)
		if !found {
			continue
		}
		if nodeStarts == nil {
			nodeStarts = staticcheckNodeLines(file)
		}
		// go/ast associates every comment with a node, the last node of the
		// file for trailing comments, so every directive has a start.
		nodeStart := nodeStarts[comment.Range.Start]
		if len(arguments) < 2 {
			problems = append(
				problems,
				*malformed(
					comment.Range,
					"staticcheck //lint:" +
						command +
						" directive requires a check list and a reason",
				),
			)
			continue
		}
		ruleIDs := staticcheckRuleIDs(arguments[0], known)
		if len(ruleIDs) == 0 {
			continue
		}
		scope := ScopeFile
		target := source.Range{Start: 0, End: len(input)}
		if command == "ignore" {
			scope, target = ScopeLine, lineRange(input, nodeStart)
			if target.Start > comment.Range.Start {
				scope = ScopeNextLine
			}
		}
		for _, ruleID := range ruleIDs {
			directives = append(
				directives,
				Directive{
					Scope: scope,
					RuleID: ruleID,
					Range: comment.Range,
					Target: target,
					Reason: strings.Join(arguments[1:], " "),
					staticcheck: true,
				},
			)
		}
	}
	return directives, problems
}
