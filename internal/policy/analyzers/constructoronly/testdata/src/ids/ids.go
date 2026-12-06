package ids

// ShipmentID is governed through the ids/... package tree.
type ShipmentID string

// OrderID is governed through the ids/... package tree.
type OrderID string

// Kind is governed through the ids/... package tree.
type Kind int

// Unknown is the package's own typed constant.
const Unknown ShipmentID = ""

// Port is an interface and so not governed.
type Port interface{ Lookup(ShipmentID) error }

type secret string

// Parse is the constructor.
func Parse(raw string) (ShipmentID, error) { return ShipmentID(raw), nil }

// Hide keeps secret used.
func Hide() any { return secret("x") }

// Route has exported fields, so other packages can fill it in a literal.
type Route struct{ From string }

// Flag is a governed boolean type.
type Flag bool

// IDs is a governed slice type.
type IDs []ShipmentID
