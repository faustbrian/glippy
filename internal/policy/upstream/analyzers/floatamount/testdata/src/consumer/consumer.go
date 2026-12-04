package consumer

import "domain"

// The money call is reached through a domain type; this package never imports
// go-money.
func Split(invoice domain.Invoice, share float64) error {
	_, err := invoice.Total.Allocate(int64(share * 100)) // want `money/no-float-amount: float64 value reaches go-money money.Money.Allocate`
	return err
}
