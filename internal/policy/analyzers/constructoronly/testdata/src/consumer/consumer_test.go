package consumer

import "money"

func fixture() money.Amount {
	var zero money.Amount
	_ = zero
	return money.Amount{}
}
