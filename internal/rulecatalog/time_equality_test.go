package rulecatalog_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTimeEqualityReportsTimeComparisons(t *testing.T) {
	t.Parallel()

	input := `package pkg

import "time"

type stamp = time.Time

type event struct{ At time.Time }

func compare(a, b time.Time, s stamp, e event, boxed any, values []time.Time) {
	_ = a == b //@ diag
	_ = a != b //@ diag
	_ = s == a //@ diag alias
	_ = e.At == values[0] //@ diag
	_ = a == time.Time{} //@ diag zero literal on the right
	_ = (time.Time{}) != b //@ diag zero literal on the left
	_ = time.Time{} == time.Time{} //@ diag literals are not storage
	_ = boxed == a //@ diag interface on the left
	_ = a != boxed //@ diag interface on the right
	_ = a.Equal(b)
	_ = a.Before(b)
	_ = &a == &b
	_ = boxed == boxed
	_ = a.Unix() == b.Unix()
	_ = a == a.UTC() // a representation check
	_ = a.Round(0) != a
	_ = e.At != normalize(e.At)
	_ = a == b.UTC() //@ diag a different value
	_ = a == normalize(b) //@ diag
	_ = a == a
	_ = e.At != e.At
	_ = values[0] == values[0]
	_ = time.Now() == time.Now() //@ diag two calls are two values
	_ = values[len(values)-1] == values[len(values)-1] //@ diag the index is a call
	_ = time.Now().UTC() == time.Now() //@ diag
	_ = normalize(time.Now()) == time.Now() //@ diag
	_ = e.At.In(time.UTC) != e.At
	_ = a == a.UTC().Truncate(time.Microsecond)
	_ = a == a.Add(0).UTC() //@ diag Add breaks the chain
	_ = a == normalize(a).UTC() //@ diag
	_ = a != combine(a, b) //@ diag two arguments
	_ = e.At != e.At.Add(0) //@ diag Add is not a representation change
	_ = at != c.at.Round(0) //@ diag a different value with the same field name
	_ = e == event{} // struct equality belongs to time-key-or-struct-equality
	_ = 1 < 2
}

func normalize(value time.Time) time.Time { return value.UTC() }

func combine(first, second time.Time) time.Time { return first }

type clock struct{ at time.Time }

var (
	at time.Time
	c clock
)
`
	got, want, messages := runAnnotatedRule(
		t,
		"time-equality",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("time-equality lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"pkg.go:10": "== on time.Time compares the location and monotonic clock reading as well as the instant | a == b",
			"pkg.go:11": "!= on time.Time compares the location and monotonic clock reading as well as the instant | a != b",
			"pkg.go:14": "comparing with time.Time{} using == misses a zero time in a location other than UTC | a == time.Time{}",
			"pkg.go:15": "comparing with time.Time{} using != misses a zero time in a location other than UTC | (time.Time{}) != b",
		} {
		if messages[key] != message {
			t.Fatalf("time-equality %s = %q, want %q", key, messages[key], message)
		}
	}
}

func TestTimeEqualityFixesCompileAndCompareInstants(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func now() time.Time { return time.Now() }

func compare(a, b time.Time, p *time.Time, boxed any) []bool {
	return []bool{
		a == b,
		a != b,
		*p == now(),
		now() != *p,
		a == time.Time{},
		(time.Time{}) != b,
		boxed == a,
	}
}
`
	want := `package sample

import "time"

func now() time.Time { return time.Now() }

func compare(a, b time.Time, p *time.Time, boxed any) []bool {
	return []bool{
		a.Equal(b),
		!a.Equal(b),
		(*p).Equal(now()),
		!now().Equal(*p),
		a.IsZero(),
		!b.IsZero(),
		boxed == a,
	}
}
`
	result := runOnePedanticRule(t, "time-equality", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 7 {
		t.Fatalf("time-equality result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		wantFixes := 1
		if index == 6 {
			wantFixes = 0
		}
		if len(diagnostic.Fixes) != wantFixes {
			t.Fatalf("time-equality fixes[%d] = %#v", index, diagnostic.Fixes)
		}
		for _, fix := range diagnostic.Fixes {
			if fix.Safety != rules.FixSuggestion {
				t.Fatalf("time-equality fix[%d] = %#v", index, fix)
			}
		}
	}
	if name := result.Files[0].Diagnostics[4].Fixes[0].Name; name != "use-time-is-zero" {
		t.Fatalf("zero comparison fix = %q", name)
	}
	if name := result.Files[0].Diagnostics[0].Fixes[0].Name; name != "use-time-equal" {
		t.Fatalf("equality fix = %q", name)
	}
	fixed := applyRuleFixes(t, input, result, "time-equality")
	if fixed != want {
		t.Fatalf("time-equality fixed source =\n%s", fixed)
	}
	// The fixed source type-checks and leaves only the interface comparison.
	again := runOnePedanticRule(t, "time-equality", fixed)
	if len(again.Files) != 1 || len(again.Files[0].Diagnostics) != 1 {
		t.Fatalf("time-equality fixed result = %#v", again)
	}
}

func TestTimeEqualityWithholdsFixesThatWouldRemoveComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func compare(a, b time.Time) (bool, bool, bool) {
	return a == /* instants */ b,
		a == time.Time{ /* zero */ },
		a /* kept */ == b
}
`
	result := runOnePedanticRule(t, "time-equality", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("time-equality comment result = %#v", result)
	}
	for index, name := range []string{"use-time-equal", "use-time-is-zero", "use-time-equal"} {
		diagnostic := result.Files[0].Diagnostics[index]
		if len(diagnostic.Fixes) != 0 ||
			!reflect.DeepEqual(
				diagnostic.WithheldFixes,
				[]rules.WithheldFix{
					{
						Name: name,
						Reason: rules.FixWithheldComments,
						Message: "replacing this comparison would remove comments",
					},
				},
			) {
			t.Fatalf("time-equality comment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestTimeKeyOrStructEqualityReportsKeysAndCompositeComparisons(t *testing.T) {
	t.Parallel()

	library := `package lib

import "time"

type Schedule map[time.Time]string //@ diag

type Names map[string]string

type Slots []time.Time

var Plain = map[time.Time]int{} //@ diag declared here
`
	input := `package pkg

import (
	"time"

	"example.com/annotated/lib"
)

type event struct {
	ID int
	At time.Time
}

type nested struct {
	Inner event
}

type pointerOnly struct {
	At *time.Time
}

type window [2]time.Time

type byDay map[time.Time]int //@ diag named map type

type local map[event]bool //@ diag

type self struct {
	Next *self
	ID int
}

type twice struct {
	First, Second self
}

func use(a, b event, n, m nested, w, v window, p, q pointerOnly, s lib.Schedule, names lib.Names, slots lib.Slots, at time.Time, own byDay, x, y self, t1, t2 twice) {
	_ = a == b //@ diag
	_ = n != m //@ diag nested struct
	_ = w == v //@ diag array
	_ = a == event{} //@ diag
	_ = p == q
	_ = x == y
	_ = t1 == t2
	_ = at == at // time-equality reports this
	_ = a.ID < b.ID
	counts := make(map[time.Time]int) //@ diag
	counts[at]++
	_ = map[[2]time.Time]bool{} //@ diag
	_ = map[string]time.Time{}
	_ = map[*time.Time]bool{}
	_ = s[at] //@ diag map type from another package
	_ = names["x"]
	_ = slots[0]
	_ = own[at]
	_ = lib.Plain[at]
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"time-key-or-struct-equality",
		map[string]string{"pkg.go": input, "lib/lib.go": library},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"time-key-or-struct-equality lines = %v, want %v (%v)",
			got,
			want,
			messages,
		)
	}
	for key, message := range
		map[string]string{
			"pkg.go:24": "time.Time map keys compare with ==, so equal instants with different locations or monotonic readings are different keys | map[time.Time]int",
			"pkg.go:26": "map key type event compares its time.Time with ==, so equal instants with different locations or monotonic readings are different keys | map[event]bool",
			"pkg.go:38": "== on event compares its time.Time with ==, including the location and monotonic clock reading | a == b",
			"pkg.go:40": "== on window compares its time.Time with ==, including the location and monotonic clock reading | w == v",
			"pkg.go:52": "time.Time map keys compare with ==, so equal instants with different locations or monotonic readings are different keys | s[at]",
		} {
		if messages[key] != message {
			t.Fatalf(
				"time-key-or-struct-equality %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestTimeEqualityRulesMetadataAndContracts(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			preset rules.Preset
			interests []rules.NodeKind
			fixes int
		}{
			{
				id: "time-equality",
				preset: rules.PresetRestriction,
				interests: []rules.NodeKind{rules.NodeBinaryExpr},
				fixes: 2,
			},
			{
				id: "time-key-or-struct-equality",
				preset: rules.PresetRestriction,
				interests: []rules.NodeKind{
					rules.NodeBinaryExpr,
					rules.NodeMapType,
					rules.NodeIndexExpr,
				},
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			metadata.RunOnGenerated ||
			len(metadata.Fixes) != test.fixes {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{rules.NewTimeEqualityRule(), rules.NewTimeKeyOrStructEqualityRule()} {
		typed := rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %v, %v", rule.Metadata().ID, findings, err)
		}
	}
	ctx := rules.NewTypesContext(
		nil,
		&ast.File{Name: ast.NewIdent("sample")},
		token.NewFileSet(),
		"",
		types.NewPackage("example.com/sample", "sample"),
		&types.Info{Types: map[ast.Expr]types.TypeAndValue{}},
		false,
		rules.OptionSet{},
		nil,
	)
	keyRule := rules.NewTimeKeyOrStructEqualityRule().(rules.TypesRule)
	findings, err := keyRule.RunTypes(ctx, &ast.Ident{Name: "value"})
	if err == nil ||
		findings != nil ||
		!strings.Contains(err.Error(), "map type or index expression") {
		t.Fatalf("time-key-or-struct-equality RunTypes(ident) = %v, %v", findings, err)
	}
}

func BenchmarkTimeEqualityPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"time-equality",
		"package sample\nimport \"time\"\nfunc Run(a, b time.Time) bool { return a == b }\n",
	)
}

func BenchmarkTimeKeyOrStructEqualityPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"time-key-or-struct-equality",
		"package sample\nimport \"time\"\ntype event struct{ At time.Time }\nfunc Run(a, b event) bool { _ = map[time.Time]int{}; return a == b }\n",
	)
}
