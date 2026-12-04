package domain

import (
	"context"

	"example.com/uuid/5"
	"example.com/uuid/v"
	"example.com/uuid/vx"
	"example.com/uuidish"
	"github.com/google/uuid"
)

// Named identifier types are the remedy, including through an alias or a
// pointer.
type OrderRef = ShipmentID

type Typed struct {
	OrderID       ShipmentID
	ParentID      *ShipmentID
	RefID         OrderRef
	TwiceID       **string
	Ids           []string
	IDs           []string
	ByID          map[string]string
	DigestID      [16]byte
	RuneKey       []rune
	SmallID       int32
	WideID        uint
	RatioID       float64
	KeyName       string
	IDLabel       string
	Paid          string
	Valid         string
	Monkey        string
	Hotkey        string
	APIKey        string
	API_Key       string
	SigningKey    []byte
	secret_key    string
	AccessKey     string
	HMACKey       []byte
	PrivateKey    []byte
	PublicKey     []byte
	EncryptionKey []byte
	OtherUUID     uuidish.UUID
	VersionID     v.UUID
	SuffixID      vx.UUID
	NumberID      five.UUID
	NullableID    uuid.NullUUID
	Shipment
	context.Context
}

// Type parameters are not bare identifier types.
type Generic[T any] struct {
	ItemID T
}

// Function types, unexported declarations and closures are not part of the
// governed API.
type Handler func(shipmentID string) (resultID string)

type hidden struct {
	ShipmentID string
}

func (hidden) Find(shipmentID string) {}

func find(shipmentID string) {}

type internalStore interface {
	Save(shipmentID string)
}

type Mixed interface {
	internalStore
	save(shipmentID string)
	~int | ~string
}

func Each(ids []string, visit func(id string)) {
	run := func(shipmentID string) { visit(shipmentID) }
	for _, id := range ids {
		run(id)
	}
}

func Unnamed(string, int64) (string, error) { return "", nil }

func Blank(_ string, keys ...string) {}

// Non-type declarations and unexported types grouped before exported ones are
// skipped without ending the declaration.
var DefaultID = "default"

type (
	hiddenGrouped struct {
		HiddenID string
	}
	VisibleAfterHidden struct {
		Note string
	}
)

// Short upper-case words that merely end in ID or KEY, credential keys and
// anonymous structs under unexported fields are not identifiers.
type Words struct {
	PAID       string
	VOID       string
	UUID2      string
	APIKEY     string
	SSHKey     []byte
	SessionKey string
	AESKey     []byte
	JWTKey     []byte
	MasterKey  []byte
	ClientKey  string
	meta       struct {
		OrderID string
	}
}
