package billing

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/faustbrian/go-math/integer"
	gomoney "github.com/faustbrian/go-money/v3"
	"github.com/faustbrian/go-money/v3/format"
	"github.com/faustbrian/go-moneyx"
)

// Decimal text, integer minor units and integer constants are the approved
// inputs, including literals spelled with exponents.
func ExactInputs(text string, cents int64, code gomoney.Code) error {
	if _, err := gomoney.ParseAmount("19.99"); err != nil {
		return err
	}
	if _, err := gomoney.ParseAmount(text); err != nil {
		return err
	}
	_, err := gomoney.FromMinorUnits(integer.New(cents+int64(1e6)), code, gomoney.Context{})
	return err
}

// Collection lengths and float comparisons that only choose a value are not
// float-derived amounts.
func ControlOnly(values []float64, limit float64) (gomoney.Amount, error) {
	input := "1.00"
	if limit > 10 {
		input = "2.00"
	}
	if _, err := gomoney.ParseAmount(strconv.Itoa(len(values))); err != nil {
		return gomoney.Amount{}, err
	}
	return gomoney.ParseAmount(choose(limit > 0, input))
}

func choose(condition bool, value string) string {
	if condition {
		return value
	}
	return "0"
}

// go-money subpackages and lookalike modules are outside the governed root.
func Outside(scale float64) error {
	_ = format.Pattern(scale)
	return moneyx.Parse(strconv.FormatFloat(scale, 'f', 2, 64))
}

// Values held in struct fields are not followed through memory.
type holder struct{ text string }

func ThroughFieldMemory(value float64) (gomoney.Amount, error) {
	current := &holder{}
	current.text = strconv.FormatFloat(value, 'f', 2, 64)
	return gomoney.ParseAmount(current.text)
}

// Stores performed inside a closure are not followed into the caller.
func ThroughClosureStore(value float64) (gomoney.Amount, error) {
	var input string
	write := func() { input = strconv.FormatFloat(value, 'f', 2, 64) }
	write()
	return gomoney.ParseAmount(input)
}

// Floats that never reach go-money are outside this rule.
func Ratio(numerator, denominator float64) float64 {
	return numerator / denominator
}

// Rate parameters, integer generic units, aliases of non-monetary floats and
// embedded types carry no float-derived amount.
type weight = float64

type Shipment struct {
	Quote
	Mass weight
}

type Quote struct {
	Reference string
}

type Quoter interface {
	Quote(rate float64) (gomoney.Amount, error)
}

func FromGenericUnits[T ~int64](units T, code gomoney.Code) (gomoney.Money, error) {
	return gomoney.FromMinorUnits(integer.New(int64(units)), code, gomoney.Context{})
}

// A generic holder whose element is an exact go-money value stays exact.
type Priced[T any] struct {
	Item  T
	Price gomoney.Money
}

// Loop-carried text and interface conversions without a float origin are
// accepted; loops terminate through the visited set.
func ThroughLoop(count int, stringer fmt.Stringer) (gomoney.Amount, error) {
	input := "1"
	for index := 0; index < count; index++ {
		input += "0"
	}
	if _, err := gomoney.ParseAmount(fmt.Sprint(any(stringer))); err != nil {
		return gomoney.Amount{}, err
	}
	return gomoney.ParseAmount(input)
}

// Values read through a caller-owned pointer are not followed into memory.
func ThroughPointer(text *string) (gomoney.Amount, error) {
	return gomoney.ParseAmount(*text)
}

func isLarge(value float64) bool { return value > 1000 }

type box struct{ value float64 }

func wrap(value float64) box { return box{value: value} }

func (current box) label() string { return "fixed" }

// Booleans and non-go-math named values computed from floats carry no
// decimal amount, so their producing calls are not followed.
func NonDecimalResults(value float64) (gomoney.Amount, error) {
	if _, err := gomoney.ParseAmount(strconv.FormatBool(isLarge(value))); err != nil {
		return gomoney.Amount{}, err
	}
	if _, err := gomoney.ParseAmount(wrap(value).label()); err != nil {
		return gomoney.Amount{}, err
	}
	return gomoney.ParseAmount(strings.Join(parts(value), ""))
}

func parts(value float64) []string {
	if value > 0 {
		return []string{"1"}
	}
	return nil
}
