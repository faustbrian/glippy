package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestManualHalfRoundingReportsConversionsOfHalfOffsets(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

type Cents int64

const half = 0.5

func cents(amount float64) int64 {
	return int64(amount*100 + 0.5) //@ diag amount can be a refund
}

func reversed(amount float64) int {
	return int(0.5 + amount) //@ diag constant first
}

func minus(amount float64) int {
	return int(amount - 0.5) //@ diag wrong for positive values
}

func named(amount float32) Cents {
	return Cents((amount + 0.5)) //@ diag named integer type and parentheses
}

func absMinus(amount float64, abs func(float64) float64) int {
	return int(abs(amount) - 0.5) //@ diag subtraction is wrong even for non-negative values
}

func typedHalf(amount float64) int {
	return int(amount + half) //@ diag a named constant 0.5 is still 0.5
}

func wrongBranch(amount float64) int {
	if amount >= 0 {
		return int(amount - 0.5) //@ diag the check proves the wrong sign
	}
	if amount < 0 || amount > 10 {
		return int(amount + 0.5) //@ diag a disjunct proves nothing
	}
	return 0
}

func others(amount float64, f func(float64) float64) (int, int, int) {
	if f(amount) >= 0 {
		return int(f(amount) + 0.5), 0, 0 //@ diag a call is not the same value twice
	}
	high := int(math.Max(amount, 0) + 0.5) //@ diag math.Max is not in the non-negative list
	floor := int(math.Floor(amount) + 0.5) //@ diag math.Floor can be negative
	return high, floor, 0
}

type reading struct{ value float64 }

func more(r reading, n int, ok bool) (int, int, int) {
	if ok {
		return int(r.value + 0.5), 0, 0 //@ diag a boolean condition checks no sign
	}
	if int(r.value+0.5) > 0 { //@ diag the conversion in the condition is not guarded by it
		return 0, int(float64(n) + 0.5), 0 //@ diag a signed integer can be negative
	}
	return 0, 0, 0
}

func indexed(amount float64, fs []func(float64) float64) int {
	return int(fs[0](amount) + 0.5) //@ diag a call through an index is not a known non-negative function
}

func reassigned(amount float64, fee float64) int64 {
	if amount >= 0 {
		amount -= fee
		return int64(amount + 0.5) //@ diag amount changed after the check
	}
	return 0
}

func shadowed(x float64) int {
	if x >= 0 {
		x := -1.5
		return int(x + 0.5) //@ diag a new x shadows the checked one
	}
	return 0
}

func deferred(amount float64) func() int {
	if amount >= 0 {
		return func() int {
			return int(amount + 0.5) //@ diag the literal may run after amount changes
		}
	}
	return nil
}

func addressed(amount float64, scale func(*float64)) int {
	if amount >= 0 {
		scale(&amount)
		return int(amount + 0.5) //@ diag the address escapes before the call
	}
	return 0
}

type holder struct{ value float64 }

func changedShapes(r holder, items []float64, p *float64, amount float64) (int, int, int, int, int) {
	if r.value >= 0 {
		r.value = -1
		return int(r.value + 0.5), 0, 0, 0, 0 //@ diag a field assignment changes the operand
	}
	if items[0] >= 0 {
		items[0] = -1
		return 0, int(items[0] + 0.5), 0, 0, 0 //@ diag an index is not a pure operand
	}
	if *p >= 0 {
		*p = -1
		return 0, 0, int(*p + 0.5), 0, 0 //@ diag a dereference is not a pure operand
	}
	if amount >= 0 {
		_ = &holder{}
		amount++
		return 0, 0, 0, int(amount + 0.5), 0 //@ diag an increment changes the operand
	}
	if math.Abs(amount) >= 0 {
		return 0, 0, 0, 0, int(amount + 0.5) //@ diag the check is on another expression
	}
	return 0, 0, 0, 0, 0
}

func throughPointer(p *holder) int {
	if p.value >= 0 {
		*p = holder{value: -1}
		return int(p.value + 0.5) //@ diag the struct behind p is replaced
	}
	return 0
}

func laterChange(amounts []float64) int {
	total := 0
	amount := amounts[0]
	for range amounts {
		if amount >= 0 {
			total += int(amount + 0.5) //@ diag the loop changes amount after the call
			amount -= 10
		}
	}
	return total
}

func rangedInto(xs []float64) int {
	total := 0
	var amount float64
	if amount >= 0 {
		for _, amount = range xs {
			total += int(amount + 0.5) //@ diag the range assigns amount
		}
	}
	return total
}

func aliased(amount float64) int {
	p := &amount
	if amount >= 0 {
		*p = -1
		return int(amount + 0.5) //@ diag p points to amount
	}
	return 0
}

func unsigned(count uint) int {
	return int(float64(count) - 0.5) //@ diag subtraction from a non-negative value
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"manual-half-rounding",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("manual-half-rounding lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:18"];
		message !=
			"converting amount - 0.5 to int truncates toward zero, so this rounds positive values the wrong way | int(amount - 0.5)" {
		t.Fatalf("manual-half-rounding minus message = %q", message)
	}
	if message := messages["sample.go:10"];
		message !=
			"converting amount * 100 + 0.5 to int64 truncates toward zero, so this rounds negative values the wrong way | int64(amount*100 + 0.5)" {
		t.Fatalf("manual-half-rounding message = %q", message)
	}
}

func TestManualHalfRoundingIgnoresNonNegativeAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

func rounded(amount float64) int64 {
	return int64(math.Round(amount * 100))
}

func floored(amount float64) int64 {
	return int64(math.Floor(amount + 0.5))
}

func absolute(amount float64) int {
	return int(math.Abs(amount) + 0.5)
}

func roots(a, b float64) (int, int, int) {
	return int(math.Sqrt(a) + 0.5), int(math.Hypot(a, b) + 0.5), int(math.Exp(a) + 0.5)
}

func counts(items []string, n uint32) (int, int) {
	return int(float64(n) + 0.5), int(float64(cap(items)) + 0.5)
}

func lengths(items []string) int {
	return int(float64(len(items)) + 0.5)
}

func constant() int {
	const value = 2.5
	return int(value + 0.5)
}

func other(amount float64) (int, int, float64) {
	return int(amount + 0.25), int(amount * 0.5), float64(amount + 0.5)
}

func split(amount float64) int {
	if amount >= 0 {
		return int(amount + 0.5)
	} else {
		return int(amount - 0.5)
	}
}

func joined(amount float64, enabled bool) int {
	if amount < 0 && enabled {
		return int(amount - 0.5)
	}
	if amount > 0 {
		return int(amount + 0.5)
	}
	return 0
}

func shapes(amount float64, scale float64) (int, int) {
	if amount > 0 || scale > 0 {
		_ = scale
	}
	if amount >= 1 {
		_ = scale
	}
	if 0 <= amount {
		return int(amount + 0.5), 0
	}
	if -amount >= 0 {
		return int(-amount + 0.5), 0
	}
	return 0, 0
}

func selectorChecked(r struct{ value float64 }) int {
	if r.value >= 0 {
		return int(r.value + 0.5)
	}
	return 0
}

func integers(n int) int {
	return int(n + 1)
}

func signed(n int32) int {
	return int(float64(n) + 0.25)
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"manual-half-rounding",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf("manual-half-rounding near misses = %v (%v)", got, messages)
	}
}

func TestManualHalfRoundingMetadata(t *testing.T) {
	t.Parallel()

	if findings, err := rules.NewManualHalfRoundingRule().(rules.TypesRule).RunTypes(
		nil,
		&ast.CallExpr{},
	);
		err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("manual-half-rounding")
	if !found {
		t.Fatal("manual-half-rounding is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		len(metadata.Examples) != 1 {
		t.Fatalf("manual-half-rounding metadata = %#v", metadata)
	}
}
