// Package outside is not a domain package.
package outside

type Request struct {
	ShipmentID string
}

func Find(shipmentID string) {}
