package billing

import (
	"fmt"
	"math"
	"strconv"

	"github.com/faustbrian/go-math/decimal"
	"github.com/faustbrian/go-math/integer"
	gomoney "github.com/faustbrian/go-money/v3"
)

func FromFormattedFloat(value float64) (gomoney.Amount, error) {
	return gomoney.ParseAmount(strconv.FormatFloat(value, 'f', 2, 64)) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func FromSprintf(value float64, code gomoney.Code) (gomoney.Money, error) {
	return gomoney.Parse(fmt.Sprintf("%.2f", value), code, gomoney.Context{}) // want `money/no-float-amount: float64 value reaches go-money money.Parse`
}

func FromScaledMinorUnits(value float32, code gomoney.Code) (gomoney.Money, error) {
	cents := integer.New(int64(math.Round(float64(value) * 100)))
	return gomoney.FromMinorUnits(cents, code, gomoney.Context{}) // want `money/no-float-amount: float64 value reaches go-money money.FromMinorUnits`
}

func FromDecimal(value float64) (gomoney.Amount, error) {
	return gomoney.AmountFromDecimal(decimal.New(int64(value))) // want `money/no-float-amount: float64 value reaches go-money money.AmountFromDecimal`
}

func ThroughBranches(value float64, exact bool, text string) (gomoney.Amount, error) {
	input := text
	if !exact {
		input = strconv.FormatFloat(value, 'f', -1, 64)
	}
	return gomoney.ParseAmount(input) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func ThroughAddressedLocal(value float64) (gomoney.Amount, error) {
	var input string
	target := &input
	*target = strconv.FormatFloat(value, 'f', 2, 64)
	return gomoney.ParseAmount(input) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

type Euros float64

func FromNamedFloat(value Euros) (gomoney.Rate, error) {
	return gomoney.ParseRate(fmt.Sprint(value)) // want `money/no-float-amount: Euros value reaches go-money money.ParseRate`
}

func AllocateByWeights(total gomoney.Money, share float64) ([]gomoney.Money, error) {
	return total.Allocate(int64(share*100), 100) // want `money/no-float-amount: float64 value reaches go-money money.Money.Allocate`
}

func InClosure(values []float64) func(int) (gomoney.Amount, error) {
	return func(index int) (gomoney.Amount, error) {
		return gomoney.ParseAmount(strconv.FormatFloat(values[index], 'f', 2, 64)) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
	}
}

func Generic[T ~float64](value T) (gomoney.Amount, error) {
	return gomoney.ParseAmount(fmt.Sprint(value)) // want `money/no-float-amount: T value reaches go-money money.ParseAmount`
}

type order struct{ rate float64 }

func FromField(current order) (gomoney.Rate, error) {
	return gomoney.ParseRate(strconv.FormatFloat(current.rate, 'f', -1, 64)) // want `money/no-float-amount: float64 value reaches go-money money.ParseRate`
}

var defaultFee, _ = gomoney.ParseAmount(strconv.FormatFloat(0.5, 'f', 2, 64)) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
