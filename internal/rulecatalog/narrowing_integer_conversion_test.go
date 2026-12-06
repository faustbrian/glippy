package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestNarrowingIntegerConversionReportsUncheckedConversions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"strconv"
)

type Cents int64

func narrow(n int64) int32 {
	return int32(n) //@ diag int64 to int32
}

func toUnsigned(n int) uint {
	return uint(n) //@ diag a negative int becomes a large uint
}

func fromUnsigned(n uint64) int64 {
	return int64(n) //@ diag a large uint64 becomes negative
}

func named(amount Cents) int32 {
	return int32(amount) //@ diag a named type is checked by its underlying type
}

func upperOnly(n int64) int32 {
	if n > math.MaxInt32 {
		return 0
	}
	return int32(n) //@ diag only the upper bound is checked
}

func otherValue(n, m int64) int32 {
	if m >= 0 && m <= math.MaxInt32 {
		return int32(n) //@ diag the check is on another value
	}
	return 0
}

func variableBound(n, limit int64) int32 {
	if n >= 0 && n <= limit {
		return int32(n) //@ diag the bound is not a constant
	}
	return 0
}

func joined(n int64, ok bool) int32 {
	if ok {
		if n < 0 || n > math.MaxInt32 {
			return 0
		}
	}
	return int32(n) //@ diag the check runs on only one path
}

func parsedWide(text string) (int32, error) {
	value, err := strconv.ParseInt(text, 10, 64)
	return int32(value), err //@ diag a 64-bit parse
}

func parsedUnsignedDefault(text string) (int, error) {
	value, err := strconv.ParseUint(text, 10, 0)
	return int(value), err //@ diag bit size 0 of ParseUint is the full uint range
}

func counter(n int) {
	for i := 0; i < n; i++ {
		_ = int16(i) //@ diag the counter is bounded only by a variable
	}
}

func wideMask(n int64) int8 {
	return int8(n & 0x1ff) //@ diag the mask is wider than the target
}

func clampedHigh(n int64) int32 {
	return int32(min(n, math.MaxInt32)) //@ diag min alone leaves the low end open
}

func shiftedSigned(n int64) int32 {
	return int32(n >> 32) //@ diag a signed shift keeps the sign
}

func remainderSigned(n int64) uint8 {
	return uint8(n % 200) //@ diag a negative remainder wraps
}

func wrappedOffset(n uint8) int8 {
	return int8(n - 128) //@ diag n - 128 wraps below zero in uint8
}

type counted struct{ n int64 }

func storedBetween(item *counted) int32 {
	if item.n < 0 || item.n > 9 {
		return 0
	}
	item.n *= 1000000000000
	return int32(item.n) //@ diag the field changes after the check
}

func closure(n int64) func() int32 {
	return func() int32 {
		return int32(n) //@ diag inside a function literal
	}
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"narrowing-integer-conversion",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"narrowing-integer-conversion lines = %v, want %v (%v)",
			got,
			want,
			messages,
		)
	}
	if message := messages["sample.go:11"];
		message !=
			"converting int64 to int32 can wrap because nothing proves the value fits | int32(n)" {
		t.Fatalf("narrowing-integer-conversion message = %q", message)
	}
	if message := messages["sample.go:23"];
		message !=
			"converting Cents to int32 can wrap because nothing proves the value fits | int32(amount)" {
		t.Fatalf("narrowing-integer-conversion named message = %q", message)
	}
}

func TestNarrowingIntegerConversionIgnoresProvenConversions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"math"
	"strconv"
)

func widening(n int32, u uint32, b byte) (int64, int64, int, uint16) {
	return int64(n), int64(u), int(b), uint16(b)
}

func sameWidth(n int64, u uint64) (int, uint) {
	return int(n), uint(u)
}

func constants() (int8, uint8) {
	const small = 100
	value := int64(small)
	return int8(value), uint8(value)
}

func earlyReturn(n int64) (int32, error) {
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, errors.New("out of range")
	}
	return int32(n), nil
}

func guarded(n int64) int32 {
	if n >= 0 && n <= math.MaxInt32 {
		return int32(n)
	}
	return 0
}

func reversed(n int) uint16 {
	if 0 <= n && math.MaxUint16 >= n {
		return uint16(n)
	}
	return 0
}

func nonNegative(n int64) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

func equal(n int64) int8 {
	if n == 7 {
		return int8(n)
	}
	return 0
}

func notEqualElse(n int64) int8 {
	if n != 7 {
		return 0
	}
	return int8(n)
}

func lengths(items []string, text string) (uint, uint64, uint32) {
	return uint(len(items)), uint64(cap(items)), uint32(len(text) % 1000)
}

func masks(n int64, u uint64) (uint8, int8, uint16, uint32) {
	return uint8(n & 0xff), int8(n & 0x7f), uint16(0xffff & n), uint32(u >> 32)
}

func remainders(u uint64, n int64) (uint8, int8) {
	return uint8(u % 256), int8(n % 100)
}

func clamped(n int64) int32 {
	return int32(max(min(n, math.MaxInt32), math.MinInt32))
}

func parsed(text string) (int32, uint8, error) {
	value, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, 0, err
	}
	small, err := strconv.ParseUint(text, 10, 8)
	return int32(value), uint8(small), err
}

func parsedOdd(text string) (int32, error) {
	value, err := strconv.ParseUint(text, 10, 31)
	return int32(value), err
}

func merged(flag bool) int8 {
	n := int64(3)
	if flag {
		n = 100
	}
	return int8(n)
}

func loops(items []int64) {
	for i := 0; i < 100; i++ {
		_ = int8(i)
	}
	for i := range items {
		_ = uint(i)
	}
	for i := 10; i > 0; i-- {
		_ = uint8(i)
	}
}

func offset(n uint64) uint8 {
	return uint8(n&7 + 1)
}

func shifted(n uint32) uint8 {
	return uint8(n >> 24)
}

type wire struct{ exponent int }

func fieldValue(items []wire) []uint8 {
	result := make([]uint8, 0, len(items))
	for _, item := range items {
		if item.exponent < 0 || item.exponent > 18 {
			return nil
		}
		result = append(result, uint8(item.exponent))
	}
	return result
}

func fieldPointer(item *wire) uint8 {
	if item.exponent < 0 || item.exponent > 18 {
		return 0
	}
	return uint8(item.exponent)
}

func floats(f float64) (int32, float32) {
	return int32(f), float32(f)
}

func typeParameter[T ~int64](value T) int64 {
	return int64(value)
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"narrowing-integer-conversion",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf("narrowing-integer-conversion near misses = %v (%v)", got, messages)
	}
}

func TestNarrowingIntegerConversionMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("narrowing-integer-conversion")
	if !found {
		t.Fatal("narrowing-integer-conversion is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireSSA ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetRestriction ||
		len(metadata.Examples) != 1 {
		t.Fatalf("narrowing-integer-conversion metadata = %#v", metadata)
	}
}
