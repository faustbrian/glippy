package domain

// A reasoned marker above a type exempts every field under it.
//
//analysis:untyped-identifier carrier webhook payload keeps the carrier's raw identifiers
type CarrierEvent struct {
	EventID   string
	CarrierID string
	Nested    struct {
		InnerID string
	}
}

type Partial struct {
	//analysis:untyped-identifier legacy column read by the reporting export
	LegacyID string
	NewID    string // want `domain/typed-identifier: field NewID has bare type string`
	Inner    struct {
		//analysis:untyped-identifier nested legacy column
		InnerID string
		OtherID string // want `domain/typed-identifier: field OtherID has bare type string`
	}
}

//analysis:untyped-identifier the external SDK callback signature takes raw identifiers
func Callback(eventID string) (replyID string) { return eventID }

func Split(
	//analysis:untyped-identifier the vendor's raw reference
	vendorID string,
	shipmentID string, // want `domain/typed-identifier: parameter shipmentID has bare type string`
) {
}

type Port interface {
	//analysis:untyped-identifier raw lookup for the legacy bridge
	Raw(legacyID string)
	Typed(rawID string) // want `domain/typed-identifier: parameter rawID has bare type string`
}

type (
	//analysis:untyped-identifier grouped wire record
	GroupedWire struct {
		WireID string
	}
)

type Reasonless struct {
	/* want `domain/typed-identifier: //analysis:untyped-identifier marker without a reason` */ //analysis:untyped-identifier
	MissingID string                                                                            // want `domain/typed-identifier: field MissingID has bare type string`
}

type Trailing struct {
	Before  string //analysis:untyped-identifier a trailing marker never applies to the next line
	AfterID string // want `domain/typed-identifier: field AfterID has bare type string`
}

type Spaced struct {
	//analysis:untyped-identifier a marker separated by a blank line does not apply

	SpacedID string // want `domain/typed-identifier: field SpacedID has bare type string`
}

//analysis:untyped-identifier a reviewed port whose methods take raw identifiers
type MarkedPort interface {
	Load(rawID string)
}

type Lookalike struct {
	//analysis:untyped-identifiers is a different directive
	LookalikeID string // want `domain/typed-identifier: field LookalikeID has bare type string`
	//analysis:untyped-identifier	tab-separated reason
	TabbedID string
}
