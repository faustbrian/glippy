package billing

import (
	"strconv"

	gomoney "github.com/faustbrian/go-money/v3"
)

// Test files may build fixtures from floats.
type fixtureInvoice struct {
	Amount float64
}

func fixtureAmount(value float64) (gomoney.Amount, error) {
	return gomoney.ParseAmount(strconv.FormatFloat(value, 'f', 2, 64))
}

// Package-level initializers in test files share the synthetic init function.
var fixtureFee, _ = gomoney.ParseAmount(strconv.FormatFloat(0.5, 'f', 2, 64))
