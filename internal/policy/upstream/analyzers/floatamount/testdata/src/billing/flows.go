package billing

import (
	"fmt"
	"strconv"

	gomoney "github.com/faustbrian/go-money/v3"
)

type decimalText string

func ThroughNamedString(value float64) (gomoney.Amount, error) {
	return gomoney.ParseAmount(string(decimalText(strconv.FormatFloat(value, 'f', 2, 64)))) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func ThroughTypeAssertion(value float64) (gomoney.Amount, error) {
	var boxed any = strconv.FormatFloat(value, 'f', 2, 64)
	return gomoney.ParseAmount(boxed.(string)) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func formatValue(value float64) (string, error) {
	return strconv.FormatFloat(value, 'f', 2, 64), nil
}

func ThroughTuple(value float64) (gomoney.Amount, error) {
	text, err := formatValue(value)
	if err != nil {
		return gomoney.Amount{}, err
	}
	return gomoney.ParseAmount(text) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func (value Euros) String() string { return strconv.FormatFloat(float64(value), 'f', 2, 64) }

func ThroughInterfaceMethod(value Euros) (gomoney.Amount, error) {
	var stringer fmt.Stringer = value
	return gomoney.ParseAmount(stringer.String()) // want `money/no-float-amount: Euros value reaches go-money money.ParseAmount`
}

func ThroughNegation(total *gomoney.Money, share float64) gomoney.Money {
	return total.Scale(-int64(-share)) // want `money/no-float-amount: float64 value reaches go-money money.Money.Scale`
}

func ThroughEscapedLocal(value float64) (gomoney.Amount, error) {
	var input string
	pointers := []*string{&input}
	*pointers[0] = "0"
	input = strconv.FormatFloat(value, 'f', 2, 64)
	return gomoney.ParseAmount(input) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

func ThroughCommaOkAssertion(value float64) (gomoney.Amount, error) {
	var boxed any = strconv.FormatFloat(value, 'f', 2, 64)
	text, ok := boxed.(string)
	if !ok {
		return gomoney.Amount{}, nil
	}
	return gomoney.ParseAmount(text) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}

// Every go-money call in a block is checked, including one after an exact call.
func ExactThenFloat(value float64) (gomoney.Amount, error) {
	_, _ = gomoney.ParseAmount("1.00")
	return gomoney.ParseAmount(strconv.FormatFloat(value, 'f', 2, 64)) // want `money/no-float-amount: float64 value reaches go-money money.ParseAmount`
}
