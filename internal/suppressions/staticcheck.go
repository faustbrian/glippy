package suppressions

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

// staticcheckRules maps each Staticcheck check that a Glippy rule ports to
// that rule, so //lint:ignore and //lint:file-ignore directives written for
// Staticcheck suppress the same findings in Glippy.
var staticcheckRules = map[string][]string{
	"S1000": {"single-case-select"},
	"S1001": {"manual-copy-loop"},
	"S1003": {"index-for-contains"},
	"S1004": {"compare-for-equal"},
	"S1006": {"for-true-loop"},
	"S1007": {"escaped-regexp-literal"},
	"S1008": {"if-return-condition"},
	"S1011": {"manual-append-loop"},
	"S1016": {"struct-literal-conversion"},
	"S1017": {"manual-trim"},
	"S1018": {"manual-slide-loop"},
	"S1019": {"redundant-make-argument"},
	"S1020": {"redundant-assertion-nil-check"},
	"S1021": {"split-declaration-assignment"},
	"S1023": {"redundant-jump"},
	"S1028": {"errors-new-sprintf"},
	"S1031": {"redundant-range-guard"},
	"S1032": {"sort-wrapper-call"},
	"S1033": {"redundant-delete-guard"},
	"S1034": {"type-switch-reassertion"},
	"S1035": {"redundant-canonical-header-key"},
	"S1036": {"redundant-map-access-guard"},
	"S1037": {"elaborate-sleep"},
	"S1038": {"print-of-sprintf"},
	"S1040": {"redundant-type-assertion"},
	"SA1001": {"invalid-template"},
	"SA1002": {"invalid-time-parse-layout"},
	"SA1005": {"exec-command-shell-string"},
	"SA1007": {"invalid-url"},
	"SA1011": {"invalid-utf8-cutset"},
	"SA1013": {"swapped-seek-arguments"},
	"SA1020": {"invalid-listen-address"},
	"SA1023": {"writer-modifies-buffer"},
	"SA1025": {"timer-reset-result"},
	"SA1026": {"unsupported-marshal"},
	"SA2002": {"goroutine-test-termination"},
	"SA3001": {"benchmark-n-assignment"},
	"SA4000": {"identical-operands"},
	"SA4001": {"ineffective-copy"},
	"SA4008": {"loop-condition-unchanged"},
	"SA4009": {"overwritten-parameter"},
	"SA4013": {"double-negation"},
	"SA4015": {"pointless-integer-rounding"},
	"SA4017": {"discarded-pure-result"},
	"SA4024": {"tautological-comparison"},
	"SA4028": {"tautological-comparison"},
	"SA4032": {"impossible-platform-comparison"},
	"SA9004": {"partially-typed-const-group"},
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
// ignore directive comment, split on spaces as Staticcheck splits them.
func staticcheckDirective(raw string) (string, []string, bool) {
	rest, found := strings.CutPrefix(raw, "//lint:")
	if !found {
		return "", nil, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 || (fields[0] != "ignore" && fields[0] != "file-ignore") {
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

// parseStaticcheckDirectives converts //lint:ignore and //lint:file-ignore
// comments into Glippy directives. A line ignore owns the line of the code it
// annotates: its own line when it trails code, or else the next line that is
// neither blank nor only a comment. A file ignore owns the whole file wherever
// it appears. The directives made from one comment share a group, so the
// comment counts as used when any of them suppresses a diagnostic.
func parseStaticcheckDirectives(
	file *source.File,
	known map[string]struct{},
) ([]Directive, []Problem) {
	input := file.Bytes()
	directives := make([]Directive, 0)
	problems := make([]Problem, 0)
	group := 0
	for _, comment := range file.Comments() {
		command, arguments, found := staticcheckDirective(comment.Raw)
		if !found {
			continue
		}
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
		quiet := false
		for _, check := range strings.Split(arguments[0], ",") {
			quiet = quiet || strings.EqualFold(check, "U1000")
		}
		if len(ruleIDs) == 0 {
			continue
		}
		scope := ScopeFile
		target := source.Range{Start: 0, End: len(input)}
		if command == "ignore" {
			line := lineRange(input, comment.Range.Start)
			if len(bytes.TrimSpace(input[line.Start:comment.Range.Start])) != 0 {
				scope, target = ScopeLine, line
			} else {
				scope, target = ScopeNextLine, nextCodeLineRange(
					input,
					comment.Range.End,
				)
			}
		}
		group++
		for _, ruleID := range ruleIDs {
			directives = append(
				directives,
				Directive{
					Scope: scope,
					RuleID: ruleID,
					Range: comment.Range,
					Target: target,
					Reason: strings.Join(arguments[1:], " "),
					group: group,
					quiet: quiet,
				},
			)
		}
	}
	return directives, problems
}

// nextCodeLineRange returns the first line after offset that is neither blank
// nor only a line comment, or an empty range at the end of input.
func nextCodeLineRange(input []byte, offset int) source.Range {
	line := nextLineRange(input, offset)
	for line.Start < len(input) {
		text := bytes.TrimSpace(input[line.Start:line.End])
		if len(text) != 0 && !bytes.HasPrefix(text, []byte("//")) {
			return line
		}
		line = nextLineRange(input, line.Start)
	}
	return line
}
