package plain

import "strconv"

// Packages without go-money still receive declaration checks only.
type Quote struct {
	Price float64 // want `money/no-float-amount: field Price has floating-point type float64`
}

func Format(value float64) string {
	return strconv.FormatFloat(value, 'f', 2, 64)
}
