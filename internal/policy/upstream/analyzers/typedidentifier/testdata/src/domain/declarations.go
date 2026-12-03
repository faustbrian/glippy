package domain

import (
	"context"

	gofrs "github.com/gofrs/uuid/v5"
	"github.com/google/uuid"
	satori "github.com/satori/go.uuid"
)

type text = string

type Shipment struct {
	ID             string      // want `domain/typed-identifier: field ID has bare type string; declare a named identifier type`
	OrderID        int64       // want `domain/typed-identifier: field OrderID has bare type int64`
	CustomerId     int         // want `domain/typed-identifier: field CustomerId has bare type int`
	CarrierUUID    uuid.UUID   // want `domain/typed-identifier: field CarrierUUID has bare type github.com/google/uuid.UUID`
	ParcelUuid     gofrs.UUID  // want `domain/typed-identifier: field ParcelUuid has bare type github.com/gofrs/uuid/v5.UUID`
	LabelUUID      satori.UUID // want `domain/typed-identifier: field LabelUUID has bare type github.com/satori/go.uuid.UUID`
	ParentID       *string     // want `domain/typed-identifier: field ParentID has bare type \*string`
	IdempotencyKey []byte      // want `domain/typed-identifier: field IdempotencyKey has bare type \[\]byte`
	SequenceID     uint64      // want `domain/typed-identifier: field SequenceID has bare type uint64`
	Tracking_id    text        // want `domain/typed-identifier: field Tracking_id has bare type text`
	HTTPKey        *text       // want `domain/typed-identifier: field HTTPKey has bare type \*text`
	RawKey         []uint8     // want `domain/typed-identifier: field RawKey has bare type \[\]uint8`
	Key            string      // want `domain/typed-identifier: field Key has bare type string`
	API_ID         string      // want `domain/typed-identifier: field API_ID has bare type string`
	SecretKeyKey   string      // want `domain/typed-identifier: field SecretKeyKey has bare type string`
	LookupKey      string      // want `domain/typed-identifier: field LookupKey has bare type string`
	Route          struct {
		LegID string // want `domain/typed-identifier: field LegID has bare type string`
	}
	Note    string
	OwnerID ShipmentID
}

type ShipmentID string

func Find(ctx context.Context, shipmentID string) (orderID int64, err error) { // want `domain/typed-identifier: parameter shipmentID has bare type string` `domain/typed-identifier: result orderID has bare type int64`
	return 0, ctx.Err()
}

func (*Shipment) Assign(id string, uuid uuid.UUID) {} // want `domain/typed-identifier: parameter id has bare type string` `domain/typed-identifier: parameter uuid has bare type github.com/google/uuid.UUID`

func (Shipment) Rename(key string) {} // want `domain/typed-identifier: parameter key has bare type string`

type Repository[T any] struct{}

func (*Repository[T]) Load(recordID string) {} // want `domain/typed-identifier: parameter recordID has bare type string`

type Index[K comparable, V any] struct{}

func (Index[K, V]) Get(entryKey string) {} // want `domain/typed-identifier: parameter entryKey has bare type string`

type Store interface {
	Save(ctx context.Context, shipmentID string) error // want `domain/typed-identifier: parameter shipmentID has bare type string`
	Lookup(a_id string) (resultID int)                 // want `domain/typed-identifier: parameter a_id has bare type string` `domain/typed-identifier: result resultID has bare type int`
}

// Later names and fields of one declaration are still checked after an
// accepted one.
type Pair struct {
	Name, PeerID string // want `domain/typed-identifier: field PeerID has bare type string`
	unexportedID string
	ExportedID   string // want `domain/typed-identifier: field ExportedID has bare type string`
}

type (
	Grouped struct {
		GroupID string // want `domain/typed-identifier: field GroupID has bare type string`
	}
	Second struct {
		SecondID string // want `domain/typed-identifier: field SecondID has bare type string`
	}
)

type (
	hiddenFirst struct {
		HiddenID string
	}
	ExportedAfterHidden struct {
		AfterHiddenID string // want `domain/typed-identifier: field AfterHiddenID has bare type string`
	}
)

// An upper-case final word ends in ID or KEY after at least three letters.
type Codes struct {
	CustomerVATID string // want `domain/typed-identifier: field CustomerVATID has bare type string`
	APIID         string // want `domain/typed-identifier: field APIID has bare type string`
	SKUID         int64  // want `domain/typed-identifier: field SKUID has bare type int64`
	ORDERUUID     string // want `domain/typed-identifier: field ORDERUUID has bare type string`
	SKUKEY        string // want `domain/typed-identifier: field SKUKEY has bare type string`
	CardKey       string // want `domain/typed-identifier: field CardKey has bare type string`
}
