// Package wire is an allowed DTO package inside the governed domain tree.
package wire

type ShipmentRequest struct {
	ShipmentID string `json:"shipment_id"`
}

func Decode(shipmentID string) ShipmentRequest { return ShipmentRequest{ShipmentID: shipmentID} }
