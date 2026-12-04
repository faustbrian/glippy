package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestNonStrictSortComparatorReportsNonStrictLessFunctions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"cmp"
	"sort"
	ordering "sort"
	"strings"
)

type item struct {
	rank int
	name string
}

func sortItems(items []item) bool {
	sort.Slice(items, func(i, j int) bool { return items[i].rank <= items[j].rank })
	ordering.SliceStable(items, func(i, j int) bool {
		if items[i].rank != items[j].rank {
			return items[i].rank > items[j].rank
		}
		return (items[i].name >= items[j].name)
	})
	return sort.SliceIsSorted(items, func(i, j int) bool {
		return items[i].rank < items[j].rank || (items[i].rank == items[j].rank && items[i].name <= items[j].name)
	})
}

type byRank []item

func (b byRank) Len() int { return len(b) }

func (b byRank) Swap(i, j int) { b[i], b[j] = b[j], b[i] }

func (b byRank) Less(i, j int) bool { return b[i].rank <= b[j].rank }

type byName struct{ items []item }

func (b *byName) Len() int { return len(b.items) }

func (b *byName) Swap(i, j int) { b.items[i], b.items[j] = b.items[j], b.items[i] }

func (b *byName) Less(i, j int) bool { return b.items[i].name >= b.items[j].name }

func negatedAndIf(items []item) {
	sort.Slice((items), func(i, j int) bool { return !(items[i].rank > items[j].rank) })
	sort.Slice(items, func(a, b int) bool {
		if items[a].name <=
			items[b].name {
			return true
		}
		return false
	})
}

type ordered[T int | string] []T

func (o ordered[T]) Len() int { return len(o) }

func (o *ordered[T]) Swap(i, j int) {}

func (o ordered[T]) Less(i, j int) bool { return o[j] >= o[i] }

type base struct{}

func (base) Len() int { return 0 }

func (base) Swap(i, j int) {}

type embedded struct {
	base
	values []int
}

func (e embedded) Less(i, j int) bool { return e.values[i] <= e.values[j] }

type named string

func (n named) Compare(other named) int { return strings.Compare(string(n), string(other)) }

func aliasesThreeWayAndParenthesized(items []item, names []named, values []int) {
	sort.Slice(items, func(i, j int) bool {
		a := items[i]
		var b = items[j]
		return a.rank <= b.rank
	})
	sort.Slice(items, func(i, j int) bool { return strings.Compare(items[i].name, items[j].name) <= 0 })
	sort.Slice(items, func(i, j int) bool { return cmp.Compare(items[i].rank, items[j].rank) <= 0 })
	sort.Slice(items, func(i, j int) bool {
		return 0 >= bytes.Compare([]byte(items[i].name), []byte(items[j].name))
	})
	sort.Slice(names, func(i, j int) bool { return names[i].Compare(names[j]) <= 0 })
	sort.Slice(values, func(i, j int) bool { return values[i]-values[j] <= 0 })
	sort.Slice(values, (func(i, j int) bool { return values[i] <= values[j] }))
}

func guardReturnsTrue(items []item) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].rank == items[j].rank {
			return true
		}
		return items[i].rank <= items[j].rank
	})
}
`
	result := runOnePedanticRule(t, "non-strict-sort-comparator", input)
	want := []string{
		"items[i].rank <= items[j].rank",
		"items[i].name >= items[j].name",
		"items[i].name <= items[j].name",
		"b[i].rank <= b[j].rank",
		"b.items[i].name >= b.items[j].name",
		"!(items[i].rank > items[j].rank)",
		"items[a].name <=\n\t\t\titems[b].name",
		"o[j] >= o[i]",
		"e.values[i] <= e.values[j]",
		"a.rank <= b.rank",
		"strings.Compare(items[i].name, items[j].name) <= 0",
		"cmp.Compare(items[i].rank, items[j].rank) <= 0",
		"0 >= bytes.Compare([]byte(items[i].name), []byte(items[j].name))",
		"names[i].Compare(names[j]) <= 0",
		"values[i]-values[j] <= 0",
		"values[i] <= values[j]",
		"items[i].rank <= items[j].rank",
	}
	operators := []string{
		"<=",
		">=",
		"<=",
		"<=",
		">=",
		"<=",
		"<=",
		">=",
		"<=",
		"<=",
		"<=",
		"<=",
		">=",
		"<=",
		"<=",
		"<=",
		"<=",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("non-strict-sort-comparator result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		strict := "<"
		if operators[index] == ">=" {
			strict = ">"
		}
		if diagnostic.RuleID != "non-strict-sort-comparator" ||
			diagnostic.MessageKey != "non-strict-sort-comparator" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			diagnostic.Message !=
				"less function returns a " +
					operators[index] +
					" comparison, so equal elements are less than each other" ||
			diagnostic.Help !=
				"use " + strict + " and break ties with another key if needed" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"non-strict-sort-comparator diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		searchFrom = start + len(want[index])
	}
}

func TestNonStrictSortComparatorIgnoresStrictAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"slices"
	"sort"
)

type item struct{ rank, order int }

func less(a, b item) bool { return a.rank <= b.rank }

func strict(items []item, other func(i, j int) bool) {
	sort.Slice(items, func(i, j int) bool { return items[i].rank < items[j].rank })
	sort.Slice(items, other)
	sort.Slice(items, func(i, j int) bool { return less(items[i], items[j]) })
	sort.Slice(items, func(i, j int) bool {
		check := func() bool { return items[i].rank <= items[j].rank }
		_ = check
		return items[i].rank > items[j].rank
	})
	slices.SortFunc(items, func(a, b item) int {
		if a.rank <= b.rank {
			return -1
		}
		return 1
	})
	_ = sort.Search(len(items), func(i int) bool { return items[i].rank >= 3 })
}

type job struct{ priority int }

func partitions(jobs []job, urgent int, items []item) {
	sort.SliceStable(jobs, func(i, j int) bool {
		return jobs[i].priority >= urgent && jobs[j].priority < urgent
	})
	sort.Slice(items, func(i, j int) bool {
		return items[i].rank <= items[j].rank && items[i].rank != items[j].rank
	})
	sort.Slice(items, func(i, j int) bool { return check(items[i].rank <= items[j].rank) })
	sort.Slice(items, func(i, j int) bool { return items[i].rank <= items[i].rank+1 })
}

func check(value bool) bool { return value }

func negatedGuardedAndReassigned(items []item) {
	sort.Slice(items, func(i, j int) bool {
		return !(items[i].rank > items[j].rank) && items[i].rank != items[j].rank
	})
	sort.Slice(items, func(i, j int) bool {
		if items[i].rank == items[j].rank {
			return items[i].order < items[j].order
		}
		return items[i].rank <= items[j].rank
	})
	sort.Slice(items, func(i, j int) bool {
		a := items[i]
		a = items[0]
		return a.rank <= items[j].rank
	})
	sort.Slice(items, func(i, j int) bool {
		switch {
		case items[i].order != 0:
			if items[i].rank == items[j].rank {
				return items[i].order < items[j].order
			}
			return items[i].rank <= items[j].rank
		}
		return false
	})
}

type notSortable []item

func (n notSortable) Less(i, j int) bool { return n[i].rank <= n[j].rank }

type wrongSignature []item

func (w wrongSignature) Len() int { return len(w) }

func (w wrongSignature) Swap(i, j int) {}

func (w wrongSignature) Less(a, b item) bool { return a.rank <= b.rank }

type twoResults []item

func (t twoResults) Len() int { return len(t) }

func (t twoResults) Swap(i, j int) {}

func (t twoResults) Less(i, j int) bool {
	ok := t[i].rank <= t[j].rank
	return ok && t[i].rank != t[j].rank
}
`
	result := runOnePedanticRule(t, "non-strict-sort-comparator", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("non-strict-sort-comparator negative result = %#v", result)
	}
}

func TestNonStrictSortComparatorHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sortstrict\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "sort"

func suppressed(values []int) {
	//glippy:ignore non-strict-sort-comparator -- values are unique by construction
	sort.Slice(values, func(i, j int) bool { return values[i] <= values[j] })
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "sort"

func generated(values []int) {
	sort.Slice(values, func(i, j int) bool { return values[i] <= values[j] })
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "sort"

func invalid(values []int) {
	var broken string = 1
	_ = broken
	sort.Slice(values, func(i, j int) bool { return values[i] <= values[j] })
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"non-strict-sort-comparator": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("non-strict-sort-comparator policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"non-strict-sort-comparator" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed non-strict-sort-comparator result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded non-strict-sort-comparator result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestNonStrictSortComparatorMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"non-strict-sort-comparator": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 non-strict-sort-comparator selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("non-strict-sort-comparator")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeCallExpr, rules.NodeFuncDecl},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("non-strict-sort-comparator metadata = %#v, found = %v", metadata, found)
	}
}

func TestNonStrictSortComparatorRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewNonStrictSortComparatorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkNonStrictSortComparatorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"non-strict-sort-comparator",
		"package sample\nimport \"sort\"\nfunc run(values []int) {\n\tsort.Slice(values, func(i, j int) bool { return values[i] <= values[j] })\n}\n",
	)
}
