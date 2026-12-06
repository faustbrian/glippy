package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestManualHalfRoundingReportsConversionsOfHalfOffsets(t *testing.T) {
	t.Parallel()

	input := `package sample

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
	if message := messages["sample.go:16"];
		message !=
			"converting amount - 0.5 to int truncates toward zero, so this rounds positive values the wrong way | int(amount - 0.5)" {
		t.Fatalf("manual-half-rounding minus message = %q", message)
	}
	if message := messages["sample.go:8"];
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
