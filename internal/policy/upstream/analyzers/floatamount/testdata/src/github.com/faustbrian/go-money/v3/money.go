package money

import (
	"context"

	"github.com/faustbrian/go-math/decimal"
	"github.com/faustbrian/go-math/integer"
)

type Code string

type Context struct{}

type Money struct{}

type Amount struct{}

type Rate struct{}

func Parse(input string, code Code, context Context) (Money, error) { return Money{}, nil }

func ParseAmount(input string) (Amount, error) { return Amount{}, nil }

func FromMinorUnits(units integer.Integer, code Code, context Context) (Money, error) {
	return Money{}, nil
}

func AmountFromDecimal(value decimal.Decimal) (Amount, error) { return Amount{}, nil }

func ParseRate(input string) (Rate, error) { return Rate{}, nil }

func (Money) Allocate(ratios ...int64) ([]Money, error) { return nil, nil }

func (Money) String() string { return "" }

func (*Money) Scale(factor int64) Money { return Money{} }

func (Money) Add(Money) (Money, error) { return Money{}, nil }

func Convert(ctx context.Context, source Money, target Code) (Money, error) { return Money{}, nil }
