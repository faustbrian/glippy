package main

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Status says how Glippy stands to one Staticcheck check.
type Status string

const (
	// Covered means the rules are designed to report what the check
	// reports; compare lists the remaining differences.
	Covered Status = "covered"
	// Partial means the rules' documented scope is narrower than the
	// check's; the note says how. compare does not diff it.
	Partial Status = "partial"
	// Pending means a port is in progress under the named ticket.
	Pending Status = "pending"
	// Gap means no Glippy rule reports it yet.
	Gap Status = "gap"
	// OutOfScope means Glippy deliberately does not report it.
	OutOfScope Status = "out of scope"
)

// Check maps one Staticcheck check to Glippy.
type Check struct {
	ID string
	Status Status
	Rules []string
	Note string
}

//go:embed testdata/checks.txt
var checkList string

// staticcheckTitles reads the pinned Staticcheck check list: one check per
// line, its ID and title, after a comment line.
func staticcheckTitles() (map[string]string, []string, error) {
	titles := make(map[string]string)
	var order []string
	for _, line := range strings.Split(strings.TrimSpace(checkList), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		id, title, found := strings.Cut(line, " ")
		if !found || id == "" || title == "" {
			return nil, nil, fmt.Errorf("malformed check line %q", line)
		}
		if _, duplicate := titles[id]; duplicate {
			return nil, nil, fmt.Errorf("check %s is listed twice", id)
		}
		titles[id] = title
		order = append(order, id)
	}
	return titles, order, nil
}

// CoveredChecks returns the IDs of the covered checks, which compare diffs.
func CoveredChecks() []string {
	return coveredChecks(checks)
}

func coveredChecks(mapping []Check) []string {
	var ids []string
	for _, check := range mapping {
		if check.Status == Covered {
			ids = append(ids, check.ID)
		}
	}
	return ids
}

// CoveredRules maps each rule of a covered check to every covered check it
// reports.
func CoveredRules() (map[string][]string, error) {
	return coveredRules(checks)
}

func coveredRules(mapping []Check) (map[string][]string, error) {
	covers := make(map[string][]string)
	for _, check := range mapping {
		if check.Status != Covered {
			continue
		}
		if len(check.Rules) == 0 {
			return nil, fmt.Errorf("covered check %s names no rule", check.ID)
		}
		for _, rule := range check.Rules {
			covers[rule] = append(covers[rule], check.ID)
		}
	}
	return covers, nil
}

// PartialChecks returns the IDs of the partially covered checks.
func PartialChecks() []string {
	var ids []string
	for _, check := range checks {
		if check.Status == Partial {
			ids = append(ids, check.ID)
		}
	}
	return ids
}

// PartialRules maps each rule of a partial check to its partial checks.
func PartialRules() map[string][]string {
	rules := make(map[string][]string)
	for _, check := range checks {
		if check.Status != Partial {
			continue
		}
		for _, rule := range check.Rules {
			rules[rule] = append(rules[rule], check.ID)
		}
	}
	return rules
}

func sortedKeys(values map[string][]string) []string {
	return slices.Sorted(maps.Keys(values))
}

var families = []struct {
	prefix, title string
}{
	{"SA", "Correctness (SA)"},
	{"S1", "Simplifications (S1)"},
	{"ST", "Style (ST)"},
	{"QF", "Quick fixes (QF)"},
	{"U1", "Unused code (U1000)"},
}

// Table renders docs/staticcheck-parity.md from the mapping, in the order
// of the pinned check list.
func Table() (string, error) {
	return renderTable(checks)
}

func renderTable(mapping []Check) (string, error) {
	titles, order, err := staticcheckTitles()
	if err != nil {
		return "", err
	}
	byID := make(map[string]Check, len(mapping))
	for _, check := range mapping {
		if _, duplicate := byID[check.ID]; duplicate {
			return "", fmt.Errorf("check %s is mapped twice", check.ID)
		}
		if _, known := titles[check.ID]; !known {
			return "", fmt.Errorf(
				"check %s is not a %s check",
				check.ID,
				StaticcheckVersion,
			)
		}
		if !slices.Contains(
			[]Status{Covered, Partial, Pending, Gap, OutOfScope},
			check.Status,
		) {
			return "", fmt.Errorf(
				"check %s has unknown status %q",
				check.ID,
				check.Status,
			)
		}
		if (len(check.Rules) == 0) == (check.Status == Covered || check.Status == Partial) {
			return "", fmt.Errorf(
				"check %s: covered and partial checks name rules, others do not",
				check.ID,
			)
		}
		if check.Status != Covered && check.Note == "" {
			return "", fmt.Errorf(
				"check %s: a check that is not covered needs a note",
				check.ID,
			)
		}
		byID[check.ID] = check
	}
	for _, id := range order {
		if !slices.ContainsFunc(
			families,
			func(
				family struct {
					prefix, title string
				},
			) bool {
				return strings.HasPrefix(id, family.prefix)
			},
		) {
			return "", fmt.Errorf("check %s belongs to no family", id)
		}
	}
	var table strings.Builder
	table.WriteString(tableIntroduction)
	counts := make(map[Status]int)
	for _, family := range families {
		fmt.Fprintf(
			&table,
			"\n## %s\n\n| Check | Staticcheck | Glippy | Status | Note |\n| --- | --- | --- | --- | --- |\n",
			family.title,
		)
		for _, id := range order {
			if !strings.HasPrefix(id, family.prefix) {
				continue
			}
			check, mapped := byID[id]
			if !mapped {
				return "", fmt.Errorf("check %s has no mapping", id)
			}
			counts[check.Status]++
			rules := make([]string, len(check.Rules))
			for index, rule := range check.Rules {
				rules[index] = "`" + rule + "`"
			}
			fmt.Fprintf(
				&table,
				"| %s | %s | %s | %s | %s |\n",
				id,
				escapeCell(titles[id]),
				strings.Join(rules, ", "),
				check.Status,
				escapeCell(check.Note),
			)
		}
	}
	pending := ""
	if counts[Pending] != 0 {
		pending = fmt.Sprintf(", %d pending", counts[Pending])
	}
	fmt.Fprintf(
		&table,
		"\n## Summary\n\nOf %d checks, %d are covered, %d partially covered%s, %d gaps and %d out of scope.\n",
		len(order),
		counts[Covered],
		counts[Partial],
		pending,
		counts[Gap],
		counts[OutOfScope],
	)
	return table.String(), nil
}

func escapeCell(text string) string {
	return strings.ReplaceAll(text, "|", `\|`)
}

const tableIntroduction = `# Staticcheck Parity

This table maps every check of Staticcheck ` +
	StaticcheckVersion +
	` (2026.2.2) to the Glippy
rule that reports it, or says why none does. It is generated from
` +
	"`tools/staticcheckparity`" +
	`; run ` +
	"`go run . table > ../../docs/staticcheck-parity.md`" +
	` there
after changing the mapping.

- **covered**: the rules are designed to report what the check reports. The
  parity harness compares these checks and lists the remaining differences.
- **partial**: the rules' documented scope is narrower than the check's; the
  note says how.
- **gap**: no Glippy rule reports it yet; DEVELOP-6525 tracks the gaps.
- **out of scope**: Glippy deliberately does not report it, for the reason
  given.

The parity harness runs the pinned Staticcheck and Glippy with the covered
checks' rules, and the same rule options the migration sets, on module
directories for one target, normalizes both reports
to path, line and check, and lists the covered-check findings only one tool
reports. A Staticcheck finding matches any Glippy finding of one of its
rules on the same line. The harness analyses one target, linux/amd64
with cgo disabled by default, the platform the compared modules deploy to. It
does not run Staticcheck's matrix mode, which merges several build
configurations; that is an intended divergence, because code that only
builds for another target is not part of the published result:

` +
	"```sh" +
	`
cd tools/staticcheckparity
go build -o /tmp/glippy ../../cmd/glippy
go run . compare -glippy /tmp/glippy testdata/corpus
` +
	"```" +
	`

A finding that the two tools report on different lines shows up on both
sides. The harness only lists differences; the notes in the table above
say which differences are intended, and DEVELOP-6525 records the results.

To compare every module of the private application monorepo and every
golib module, one module at a time, run the make target with the two
checkouts. It builds both tools, keeps going when a module fails to load,
and writes one report per module and a totals line to summary.txt in the
output directory:

` +
	"```sh" +
	`
make staticcheck-parity APP_ROOT=/path/to/app-monorepo GOLIB_ROOT=$HOME/Developer/golib PARITY_OUT=/tmp/parity
` +
	"```" +
	`

CI runs only the harness's unit tests, with fake tools. The full
comparison needs private checkouts that CI does not have, and it takes
about half an hour, so it is a manual run whose result is recorded on
DEVELOP-6525.

## Migrating staticcheck.conf

The config command prints the Glippy configuration that selects the same
checks as the ` +
	"`staticcheck.conf`" +
	` files at or below a directory, merged
from that directory down as Staticcheck merges them, including ` +
	"`inherit`" +
	`:

` +
	"```sh" +
	`
cd tools/staticcheckparity
go run . config /path/to/module > /tmp/staticcheck.toml
` +
	"```" +
	`

Merge its tables into the module's ` +
	"`.glippy.toml`" +
	`, combining them with any
` +
	"`[lint.rules]`" +
	` table already there.

Each setting maps as follows:

- ` +
	"`checks`" +
	` becomes ` +
	"`[lint.rules]`" +
	`: each rule of a covered or partial
  check is ` +
	"`warn`" +
	` when one of its checks is enabled and ` +
	"`off`" +
	` otherwise.
  Every such rule is listed, so Staticcheck's defaults also turn off rules a
  Glippy profile would enable, such as the ones for ST1016. A subdirectory's
  file becomes a ` +
	"`[[lint.overrides]]`" +
	` entry for that directory, listing
  what differs from its nearest configured parent; put these entries after
  any existing overrides so they win for those directories.
- One Glippy rule that covers several checks cannot follow a selection that
  enables some of them and disables others. The command reports each such
  rule as not migrated, naming the disabled checks it still reports, and
  exits 1. A directory name that cannot be written as a path pattern is
  reported the same way.
- Staticcheck enables SA1019 and SA5012 by default, so the output turns on
  ` +
	"`deprecated-identifier-use`" +
	` and ` +
	"`odd-pair-argument`" +
	`, which load
  dependency syntax: analysis is slower, every dependency file counts against
  the package load limits, and editor reloads are not incremental. Disable
  them in ` +
	"`[lint.rules]`" +
	` if that cost is too high.
- When ` +
	"`exported-api-documentation`" +
	` is enabled for ST1020, ST1021, or
  ST1022, its options are set so it reports only what those checks report.
  When ` +
	"`nil-context`" +
	` is enabled for SA1012, its ` +
	"`include-tests`" +
	` option is
  set, because SA1012 also checks test files.
- ` +
	"`http_status_code_whitelist`" +
	` becomes the ` +
	"`allowed-codes`" +
	` option of
  ` +
	"`http-status-literal`" +
	`. Rule options apply to the whole module, so a
  subdirectory where the rule is on with a list different from the module
  root's is reported as not migrated. Entries that are not decimal codes never match, in
  Staticcheck too, and are dropped with a note.
- ` +
	"`initialisms`" +
	` becomes the ` +
	"`initialisms`" +
	` option of ` +
	"`identifier-naming`" +
	`
  (ST1003), and ` +
	"`dot_import_whitelist`" +
	` becomes the ` +
	"`allowed-imports`" +
	`
  option of ` +
	"`dot-import`" +
	` (ST1001). Both default to Staticcheck's lists, so
  the output sets them only when the module root changes them, and a
  subdirectory with a different list where the rule is on is reported as
  not migrated, as for status codes.
- Keys Staticcheck ignores are noted and ignored.

The walk skips ` +
	"`testdata`" +
	`, ` +
	"`vendor`" +
	`, directories whose name starts with a
dot or an underscore, and nested modules, as Staticcheck does not lint them
as part of the module. Files above the directory are not read. Staticcheck's
` +
	"`//lint:ignore`" +
	` and ` +
	"`//lint:file-ignore`" +
	` directives keep working; see the
[suppression documentation](suppressions.md#staticcheck-directives).
`
