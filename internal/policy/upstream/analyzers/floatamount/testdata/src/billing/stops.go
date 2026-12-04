package billing

import (
	"context"
	"strconv"
	"time"

	gomoney "github.com/faustbrian/go-money/v3"
)

// A float timeout shapes a context, not an amount.
func ConvertWithTimeout(parent context.Context, seconds float64, source gomoney.Money) (gomoney.Money, error) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(seconds*float64(time.Second)))
	defer cancel()
	return gomoney.Convert(ctx, source, "EUR")
}

// Only the go-money call that receives the float is reported; later go-money
// calls on its result are not reported again.
func ParseThenUse(value float64, other gomoney.Money) (gomoney.Money, string, error) {
	parsed, err := gomoney.Parse(strconv.FormatFloat(value, 'f', 2, 64), "EUR", gomoney.Context{}) // want `money/no-float-amount: float64 value reaches go-money money.Parse`
	if err != nil {
		return gomoney.Money{}, "", err
	}
	sum, err := parsed.Add(other)
	if err != nil {
		return gomoney.Money{}, "", err
	}
	again, err := gomoney.Parse(parsed.String(), "EUR", gomoney.Context{})
	return again, sum.String(), err
}

type Amounts []float64

type RefundLedger struct {
	Refunds Amounts // want `money/no-float-amount: field Refunds has floating-point type Amounts`
}
