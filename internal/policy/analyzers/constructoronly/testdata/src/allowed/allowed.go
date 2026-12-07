package allowed

import (
	"ids"
	"money"
)

// Decode is a generated or wire mapper allowed to build values directly.
func Decode(raw string) (money.Amount, ids.ShipmentID) {
	var zero money.Amount
	_ = zero
	return money.Amount{}, ids.ShipmentID(raw)
}

// Unreasoned markers are not reported in allowed packages either.
//
//analysis:constructor-bypass
var _ = 0
