package parity

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/faustbrian/glippy/internal/nilability"
)

// Classified is an expectation together with the finding class glippy must
// report for it.
type Classified struct {
	Expectation
	Class nilability.Class
}

// Finding is one nil-safety finding glippy reported on a fixture.
type Finding struct {
	File string
	Line int
	Class nilability.Class
}

// Tally counts one category's expectations and findings.
type Tally struct {
	// Expected counts the category's expectations, diverged ones included.
	Expected int
	// Matched counts expectations met by a finding of their class on their line.
	Matched int
	// Missed counts expectations no finding met, without recorded divergences.
	Missed int
	// Extra counts findings that met no expectation, without recorded divergences.
	Extra int
	// Diverged counts expectations and findings a divergence entry accounts for.
	Diverged int
}

// AtParity reports whether nothing in the category is missed or extra.
func (t Tally) AtParity() bool {
	return t.Missed == 0 && t.Extra == 0
}

// Divergences are the deliberate differences between glippy and NilAway.
type Divergences struct {
	// Missed maps an expectation key to why glippy does not report it.
	Missed map[string]string
	// Extra maps a "file:line class" key to why glippy reports a finding
	// NilAway does not expect.
	Extra map[string]string
	// ExtraCount holds how many findings an extra entry accounts for when
	// it is more than one, as several indexes in one statement give.
	ExtraCount map[string]int
}

func extraKey(file string, line int, class nilability.Class) string {
	return fmt.Sprintf("%s:%d %s", file, line, class)
}

// ReadDivergences parses the divergence file. Each entry is one line,
// "missed <file>:<line>#<index> <reason>" or "extra <file>:<line> <class> [x<count>] <reason>".
// Blank lines and lines starting with # are skipped.
func ReadDivergences(reader io.Reader) (Divergences, error) {
	divergences := Divergences{
		Missed: map[string]string{},
		Extra: map[string]string{},
		ExtraCount: map[string]int{},
	}
	lines := bufio.NewScanner(reader)
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		var key, reason string
		var target map[string]string
		switch {
		case fields[0] == "missed" && len(fields) >= 3:
			key, reason, target = fields[1], strings.Join(
				fields[2:],
				" ",
			), divergences.Missed
		case fields[0] == "extra" && len(fields) >= 4:
			if !slices.Contains(nilability.Classes(), nilability.Class(fields[2])) {
				return Divergences{}, fmt.Errorf(
					"divergence line %d: unknown class %q",
					number,
					fields[2],
				)
			}
			key, reason, target = fields[1] +
				" " +
				fields[2], strings.Join(fields[3:], " "), divergences.Extra
			if count, counted := strings.CutPrefix(fields[3], "x");
				counted && len(fields) >= 5 {
				if findings, err := strconv.Atoi(count); err == nil {
					if findings < 2 {
						return Divergences{}, fmt.Errorf(
							"divergence line %d: a count must be at least 2",
							number,
						)
					}
					divergences.ExtraCount[key] = findings
					reason = strings.Join(fields[4:], " ")
				}
			}
		default:
			return Divergences{}, fmt.Errorf(
				"divergence line %d: want \"missed <key> <reason>\" or \"extra <file>:<line> <class> <reason>\"",
				number,
			)
		}
		if _, duplicate := target[key]; duplicate {
			return Divergences{}, fmt.Errorf(
				"divergence line %d: %s is recorded twice",
				number,
				key,
			)
		}
		target[key] = reason
	}
	return divergences, lines.Err()
}

// ReadRecord parses the parity record: the categories that reached parity,
// one per line, with blank lines and # comments skipped.
func ReadRecord(reader io.Reader) ([]string, error) {
	var categories []string
	lines := bufio.NewScanner(reader)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if slices.Contains(categories, line) {
			return nil, fmt.Errorf("parity record lists %s twice", line)
		}
		categories = append(categories, line)
	}
	return categories, lines.Err()
}

// Score matches findings to expectations by file, line and class and tallies
// the result per category. A finding meets at most one expectation. It
// returns an error for every divergence entry that no longer applies, so the
// divergence file cannot keep entries for differences that are gone.
func Score(
	expectations []Classified,
	findings []Finding,
	divergences Divergences,
) (map[string]Tally, error) {
	type position struct {
		file string
		line int
	}
	reported := map[position][]Finding{}
	for _, finding := range findings {
		at := position{finding.File, finding.Line}
		reported[at] = append(reported[at], finding)
	}
	tallies := map[string]Tally{}
	var problems []string
	usedMissed := map[string]bool{}
	for _, expectation := range expectations {
		category := Category(expectation.File)
		tally := tallies[category]
		tally.Expected++
		at := position{expectation.File, expectation.Line}
		candidates := reported[at]
		index := slices.IndexFunc(
			candidates,
			func(finding Finding) bool {
				return finding.Class == expectation.Class
			},
		)
		_, diverged := divergences.Missed[expectation.Key()]
		usedMissed[expectation.Key()] = true
		switch {
		case index >= 0:
			reported[at] = slices.Delete(candidates, index, index + 1)
			tally.Matched++
			if diverged {
				problems = append(
					problems,
					fmt.Sprintf(
						"missed divergence %s is now matched; remove it",
						expectation.Key(),
					),
				)
			}
		case diverged:
			tally.Diverged++
		default:
			tally.Missed++
		}
		tallies[category] = tally
	}
	usedExtra := map[string]int{}
	positions := slices.SortedFunc(
		maps.Keys(reported),
		func(left, right position) int {
			if order := strings.Compare(left.file, right.file); order != 0 {
				return order
			}
			return left.line - right.line
		},
	)
	for _, at := range positions {
		for _, finding := range reported[at] {
			category := Category(finding.File)
			tally := tallies[category]
			key := extraKey(finding.File, finding.Line, finding.Class)
			if _, diverged := divergences.Extra[key];
				diverged && usedExtra[key] < max(1, divergences.ExtraCount[key]) {
				usedExtra[key]++
				tally.Diverged++
			} else {
				tally.Extra++
			}
			tallies[category] = tally
		}
	}
	for _, key := range slices.Sorted(maps.Keys(divergences.Missed)) {
		if !usedMissed[key] {
			problems = append(
				problems,
				fmt.Sprintf("missed divergence %s names no expectation", key),
			)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(divergences.Extra)) {
		switch want := max(1, divergences.ExtraCount[key]); {
		case usedExtra[key] == 0:
			problems = append(
				problems,
				fmt.Sprintf("extra divergence %s matches no finding", key),
			)
		case usedExtra[key] < want:
			problems = append(
				problems,
				fmt.Sprintf(
					"extra divergence %s matches %d findings, not %d",
					key,
					usedExtra[key],
					want,
				),
			)
		}
	}
	if len(problems) > 0 {
		return tallies, fmt.Errorf("stale divergences:\n%s", strings.Join(problems, "\n"))
	}
	return tallies, nil
}

// Regressions returns a problem for each recorded category that is no longer
// at parity.
func Regressions(tallies map[string]Tally, record []string) []string {
	var problems []string
	for _, category := range record {
		tally, known := tallies[category]
		switch {
		case !known:
			problems = append(
				problems,
				fmt.Sprintf(
					"parity record names %s, which has no expectations or findings",
					category,
				),
			)
		case !tally.AtParity():
			problems = append(
				problems,
				fmt.Sprintf(
					"%s regressed from parity: %d missed, %d extra",
					category,
					tally.Missed,
					tally.Extra,
				),
			)
		}
	}
	return problems
}

// Report renders the tallies as a table, one row per category in name order,
// followed by the totals.
func Report(tallies map[string]Tally, record []string) string {
	var builder strings.Builder
	table := tabwriter.NewWriter(&builder, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(table, "category\texpected\tmatched\tmissed\textra\tdiverged\tparity\t")
	var total Tally
	for _, category := range slices.Sorted(maps.Keys(tallies)) {
		tally := tallies[category]
		state := "no"
		switch {
		case slices.Contains(record, category):
			state = "recorded"
		case tally.AtParity():
			state = "reached"
		}
		fmt.Fprintf(
			table,
			"%s\t%d\t%d\t%d\t%d\t%d\t%s\t\n",
			category,
			tally.Expected,
			tally.Matched,
			tally.Missed,
			tally.Extra,
			tally.Diverged,
			state,
		)
		total.Expected += tally.Expected
		total.Matched += tally.Matched
		total.Missed += tally.Missed
		total.Extra += tally.Extra
		total.Diverged += tally.Diverged
	}
	fmt.Fprintf(
		table,
		"total\t%d\t%d\t%d\t%d\t%d\t\t\n",
		total.Expected,
		total.Matched,
		total.Missed,
		total.Extra,
		total.Diverged,
	)
	table.Flush()
	return builder.String()
}
