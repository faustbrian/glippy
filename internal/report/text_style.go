package report

import (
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

// RuleLevels hands out each rule's level note once per run.
type RuleLevels struct {
	configName string
	shown map[string]bool
}

// NewRuleLevels returns level notes that name configName, such as
// .glippy.toml, as the file to set a rule's level in.
func NewRuleLevels(configName string) *RuleLevels {
	return &RuleLevels{configName: configName, shown: map[string]bool{}}
}

// take reports whether the selection's level note is due: the first time a
// rule with a known origin is asked for.
func (l *RuleLevels) take(selection rules.Selection) bool {
	if l == nil || selection.Origin == "" || l.shown[selection.ID] {
		return false
	}
	l.shown[selection.ID] = true
	return true
}

// allowHelp says how to allow a finding of the selected rule: a suppression
// directive, and the configuration or command line that allows the rule.
func (l *RuleLevels) allowHelp(selection rules.Selection) string {
	ruleID := safeHumanText(selection.ID)
	directive := "add `//glippy:ignore " + ruleID + " -- <reason>` on the line before it"
	origin := selection.Origin
	switch {
	case origin == "`--only`":
		return "to allow it here, " + directive + ", or leave it out of `--only`"
	case strings.HasPrefix(origin, "`-F "):
		return "to allow it here, " +
			directive +
			"; `-F` keeps the command line from allowing it"
	case strings.HasPrefix(origin, "`-"):
		return "to allow it here, " +
			directive +
			", or pass `-A " +
			ruleID +
			"` after " +
			safeHumanText(origin)
	case strings.HasPrefix(origin, "`[[lint.overrides]]`"):
		return "to allow it here, " +
			directive +
			", or set " +
			allowConfigLine(selection.ID) +
			" in the `[lint.overrides.rules]` of that entry"
	}
	return "to allow it here, " +
		directive +
		", or set " +
		allowConfigLine(selection.ID) +
		" under `[lint.rules]` in " +
		safeHumanText(l.configName)
}

// allowConfigLine renders the [lint.rules] entry that turns a rule off,
// quoting a rule ID that is not a bare TOML key.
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
