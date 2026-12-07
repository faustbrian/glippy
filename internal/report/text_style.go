package report

import (
	"fmt"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
)

// TextOptions selects how the human text reporters render.
type TextOptions struct {
	// Short renders source-free, location-oriented lines instead of source
	// frames.
	Short bool
	// Color adds ANSI terminal colours in the style of rustc. Without it the
	// output holds no escape sequences.
	Color bool
	// FixCommand, when set, names the command that applies fixes, such as
	// "glippy lint", in output of a command that cannot apply them.
	FixCommand string
	// Levels, when set, says under each rule's first finding of the run
	// where the rule's level came from and how to allow the finding.
	// Renderings that share it say so once per rule across them.
	Levels *RuleLevels
	// Notes, when set, says why each rule's findings matter under the
	// rule's first finding of the run, with a pointer to glippy explain.
	// Renderings that share it say so once per rule across them.
	Notes *RuleNotes
}

// RuleNotes hands out each rule's why line once per run.
type RuleNotes struct {
	registry *rules.Registry
	shown map[string]bool
}

// NewRuleNotes returns notes for the rules of registry.
func NewRuleNotes(registry *rules.Registry) *RuleNotes {
	return &RuleNotes{registry: registry, shown: map[string]bool{}}
}

// take returns the rule's why line the first time it is asked for a rule
// that has one, and "" otherwise.
func (n *RuleNotes) take(ruleID string) string {
	if n == nil || n.shown[ruleID] {
		return ""
	}
	metadata, found := n.registry.Metadata(ruleID)
	if !found || metadata.Why == "" {
		return ""
	}
	n.shown[ruleID] = true
	return metadata.Why
}

// RuleLevels hands out each level note once per rule and origin in a run.
type RuleLevels struct {
	shown map[levelKey]bool
}

type levelKey struct {
	ruleID string
	// origin renders the origin, whose slices keep it from being a key.
	origin string
}

// NewRuleLevels returns level notes that have shown nothing yet.
func NewRuleLevels() *RuleLevels {
	return &RuleLevels{shown: map[levelKey]bool{}}
}

// take reports whether the selection's level note is due: the first time a
// rule with a known origin is asked for with that origin.
func (l *RuleLevels) take(selection rules.Selection) bool {
	key := levelKey{ruleID: selection.ID, origin: fmt.Sprintf("%#v", selection.Origin)}
	if l == nil || selection.Origin.Kind == "" || l.shown[key] {
		return false
	}
	l.shown[key] = true
	return true
}

// levelNote says which source set the rule's level, as in "`r` is set to warn
// by `[lint.rules]` in .glippy.toml and raised to error by
// `lint.warnings-as-errors`". The severity is the level before the raise.
func levelNote(ruleID string, severity string, origin rules.LevelOrigin) string {
	if origin.Raised {
		severity = string(rules.SeverityWarn)
	}
	note := "`" +
		safeHumanText(ruleID) +
		"` is set to " +
		safeHumanText(severity) +
		" by " +
		describeOrigin(origin)
	if origin.Raised {
		note += " and raised to error by `lint.warnings-as-errors`"
	}
	return note
}

// describeOrigin names a level origin in prose.
func describeOrigin(origin rules.LevelOrigin) string {
	var description string
	switch origin.Kind {
	case rules.OriginProfile:
		description = "profile `" + safeHumanText(origin.Detail) + "`"
	case rules.OriginPresets:
		description = "`" + safeHumanText(origin.Detail) + "`"
	case rules.OriginRules:
		description = "`[lint.rules]`"
	case rules.OriginOverride:
		description = "`[[lint.overrides]]` for `" +
			safeHumanText(strings.Join(origin.Paths, ", ")) +
			"`"
	case rules.OriginCLI:
		return "`" + safeHumanText(origin.Detail) + "`"
	case rules.OriginOnly:
		return "`--only`"
	}
	if origin.Group != "" {
		description += " through group `" + safeHumanText(origin.Group) + "`"
	}
	if origin.File != "" && !origin.Implicit {
		description += " in `" + safeHumanText(origin.File) + "`"
	}
	return description
}

// suppressHelp says how to allow one finding with a suppression directive.
func suppressHelp(ruleID string) string {
	return "to allow this finding, add `//glippy:ignore " +
		safeHumanText(ruleID) +
		" -- <reason>` on the line before it"
}

// allowHelp says how to allow the selected rule where its level was set: the
// configuration entry or command line that turns it off.
func allowHelp(selection rules.Selection) string {
	ruleID := safeHumanText(selection.ID)
	origin := selection.Origin
	var help string
	switch origin.Kind {
	case rules.OriginCLI:
		if origin.Level == rules.LintForbid {
			return "to allow the rule, pass `--except=" + ruleID + "`"
		}
		return "to allow the rule, pass `-A " +
			ruleID +
			"` after `" +
			safeHumanText(origin.Detail) +
			"`"
	case rules.OriginOnly:
		return "to allow the rule, leave it out of `--only`"
	case rules.OriginOverride:
		help = "to allow the rule for these files, set " +
			allowConfigLine(selection.ID) +
			" in the `[lint.overrides.rules]` of that entry in `" +
			safeHumanText(origin.File) +
			"`"
	default:
		if origin.File == "" {
			help = "to allow the rule, create `.glippy.toml` beside go.mod (or the project root) with `version = 1` and " +
				allowConfigLine(selection.ID) +
				" under `[lint.rules]`"
		} else {
			help = "to allow the rule, set " +
				allowConfigLine(selection.ID) +
				" under `[lint.rules]` in `" +
				safeHumanText(origin.File) +
				"`"
		}
	}
	if origin.Kind == rules.OriginRules &&
		!origin.Raised &&
		selection.Severity == rules.SeverityError &&
		rules.IsPolicyRuleID(selection.ID) {
		help += " and remove its `[lint.policy.promotions.\"" + ruleID + "\"]` record"
	}
	if origin.Only {
		help += " and leave it out of `--only`"
	}
	return help
}

// allowConfigLine renders the entry that turns a rule off, quoting a rule ID
// that is not a bare TOML key.
func allowConfigLine(ruleID string) string {
	key := safeHumanText(ruleID)
	if strings.Contains(ruleID, "/") {
		key = "\"" + key + "\""
	}
	return "`" + key + " = \"off\"`"
}

const (
	ansiBold = "1"
	ansiRed = "1;31"
	ansiYellow = "1;33"
	ansiBlue = "1;34"
	ansiCyan = "1;36"
	ansiGreen = "1;32"
)

// textStyle paints human output. The zero value paints nothing.
type textStyle struct {
	color bool
	fixCommand string
	levels *RuleLevels
	notes *RuleNotes
}

func newTextStyle(options TextOptions) textStyle {
	return textStyle{
		color: options.Color,
		fixCommand: options.FixCommand,
		levels: options.Levels,
		notes: options.Notes,
	}
}

func (s textStyle) paint(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s textStyle) bold(text string) string {
	return s.paint(ansiBold, text)
}

// gutter paints the line-number gutter, its bars and the --> arrow.
func (s textStyle) gutter(text string) string {
	return s.paint(ansiBlue, text)
}

// severityCode is the colour of a severity and of its primary markers.
func severityCode(severity rules.Severity) string {
	switch severity {
	case rules.SeverityError:
		return ansiRed
	case rules.SeverityWarn:
		return ansiYellow
	default:
		return ansiBold
	}
}

// marker paints the carets of a frame marker line, leaving its leading
// alignment spaces plain.
func (s textStyle) marker(code, marker string) string {
	carets := strings.TrimLeft(marker, " ")
	return marker[:len(marker) - len(carets)] + s.paint(code, carets)
}

// helpText renders a help that is only a link as "for further information
// visit <link>", as clippy does, and other help unchanged.
func helpText(help string) string {
	help = safeHumanText(help)
	if !strings.ContainsAny(help, " \t") &&
		(strings.HasPrefix(help, "https://") || strings.HasPrefix(help, "http://")) {
		return "for further information visit " + help
	}
	return help
}
