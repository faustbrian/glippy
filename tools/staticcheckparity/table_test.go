package main

import (
	"bufio"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestMappingCoversEveryCheckWithKnownRules checks the mapping against the
// pinned check list and Glippy's v1 rule contract.
func TestMappingCoversEveryCheckWithKnownRules(t *testing.T) {
	t.Parallel()

	file, err := os.Open("../../testdata/contracts/v1/rules.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var known []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		id, _, _ := strings.Cut(scanner.Text(), "\t")
		known = append(known, id)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	_, order, err := staticcheckTitles()
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != len(checks) {
		t.Fatalf("%d checks listed, %d mapped", len(order), len(checks))
	}
	for _, check := range checks {
		for _, rule := range check.Rules {
			if !slices.Contains(known, rule) {
				t.Errorf("check %s names unknown rule %q", check.ID, rule)
			}
		}
	}
	if _, err := Table(); err != nil {
		t.Fatal(err)
	}
}

// TestPublishedTableIsCurrent keeps docs/staticcheck-parity.md generated
// from the mapping.
func TestPublishedTableIsCurrent(t *testing.T) {
	t.Parallel()

	published, err := os.ReadFile("../../docs/staticcheck-parity.md")
	if err != nil {
		t.Fatal(err)
	}
	table, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	if string(published) != table {
		t.Fatal(
			"docs/staticcheck-parity.md is stale; run go run . table > ../../docs/staticcheck-parity.md",
		)
	}
}

func TestTableRejectsInconsistentMappings(t *testing.T) {
	t.Parallel()

	original := checks
	for _, test := range
		[]struct {
			name string
			edit func([]Check) []Check
			want string
		}{
			{
				"duplicate",
				func(c []Check) []Check {
					return append(c, c[0])
				},
				"mapped twice",
			},
			{
				"unknown",
				func(c []Check) []Check {
					return append(
						c,
						Check{ID: "SA0000", Status: Gap, Note: "x"},
					)
				},
				"is not a",
			},
			{
				"missing",
				func(c []Check) []Check {
					return c[1:]
				},
				"has no mapping",
			},
			{
				"covered without rules",
				func(c []Check) []Check {
					c = slices.Clone(c)
					c[0] = Check{ID: c[0].ID, Status: Covered}
					return c
				},
				"covered and partial checks name rules",
			},
			{
				"gap with rules",
				func(c []Check) []Check {
					c = slices.Clone(c)
					c[0] = Check{
						ID: c[0].ID,
						Status: Gap,
						Rules: []string{"x"},
						Note: "x",
					}
					return c
				},
				"covered and partial checks name rules",
			},
			{
				"unknown status",
				func(c []Check) []Check {
					c = slices.Clone(c)
					c[0] = Check{ID: c[0].ID, Status: "done", Note: "x"}
					return c
				},
				"unknown status",
			},
			{
				"gap without note",
				func(c []Check) []Check {
					c = slices.Clone(c)
					c[0] = Check{ID: c[0].ID, Status: Gap}
					return c
				},
				"needs a note",
			},
		} {
		if _, err := renderTable(test.edit(slices.Clone(original)));
			err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Table() error = %v, want %q", test.name, err, test.want)
		}
	}
}

func TestCoveredRulesRejectCoveredCheckWithoutRules(t *testing.T) {
	t.Parallel()

	if _, err := coveredRules([]Check{{ID: "SA1000", Status: Covered}}); err == nil {
		t.Fatal("CoveredRules accepted a covered check without rules")
	}
	mapping := []Check{
		{ID: "SA4024", Status: Covered, Rules: []string{"tautological-comparison"}},
		{ID: "SA4028", Status: Covered, Rules: []string{"tautological-comparison"}},
		{ID: "SA1024", Status: Gap, Note: "x"},
	}
	covers, err := coveredRules(mapping)
	if err != nil ||
		!slices.Equal(covers["tautological-comparison"], []string{"SA4024", "SA4028"}) ||
		len(covers) != 1 {
		t.Fatalf("CoveredRules() = %v, %v", covers, err)
	}
	if !slices.Contains(PartialChecks(), "SA4003") ||
		!slices.Contains(PartialRules()["impossible-comparison"], "SA4003") {
		t.Fatalf("partial checks = %v", PartialChecks())
	}
	if !slices.Equal(coveredChecks(mapping), []string{"SA4024", "SA4028"}) {
		t.Fatalf("coveredChecks() = %v", coveredChecks(mapping))
	}
}

func TestSummaryCountsPendingOnlyWhenPresent(t *testing.T) {
	t.Parallel()

	mapping := slices.Clone(checks)
	mapping[0] = Check{ID: mapping[0].ID, Status: Pending, Note: "x"}
	table, err := renderTable(mapping)
	if err != nil || !strings.Contains(table, ", 1 pending,") {
		t.Fatalf("summary without the pending count: %v", err)
	}
	table, err = Table()
	if err != nil || strings.Contains(table, "pending") {
		t.Fatalf("summary names pending with none: %v", err)
	}
}
