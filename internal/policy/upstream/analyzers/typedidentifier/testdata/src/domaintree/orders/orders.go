// Package orders is governed by an exact package entry.
package orders

type Order struct {
	OrderID string // want `domain/typed-identifier: field OrderID has bare type string`
}
