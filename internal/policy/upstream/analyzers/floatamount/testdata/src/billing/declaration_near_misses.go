package billing

import gomoney "github.com/faustbrian/go-money/v3"

// Rates, ratios, percentages and non-monetary measures are not amounts, and
// go-money or integer amounts are already exact.
type Pricing struct {
	TaxRate         float64
	PriceRatio      float64
	DiscountPercent float64
	TotalWeight     float64
	Totality        float64
	PriceUSD        float64
	Amount          gomoney.Money
	AmountMinor     int64
	Cents           int64
	PricesByCountry map[string]float64
}

// Unnamed parameters and results carry no monetary name.
type Converter func(float64) float64

// Local variables are not declarations governed by this rule.
func LocalOnly() float64 {
	price := 1.5
	return price
}

// A type parameter that admits non-float types is not a float type.
type Mixed[T ~int64 | ~float64] struct {
	Amount T
}

// Blank names and unconstrained or comparable type parameters carry no
// monetary float.
type Padding struct {
	_ float64
}

type Any[T any] struct {
	Amount T
}

type Keyed[T comparable] struct {
	Price T
}

type numberSet interface{ ~int64 | ~float64 }

type NestedMixed[T interface{ numberSet }] struct {
	Fee T
}
