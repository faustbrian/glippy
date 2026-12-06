package consumer

import (
	"errors"
	"ids"
	"ids/sub"
	"money"
)

// Order holds governed fields; declaring them is not a construction.
type Order struct {
	ID ids.ShipmentID
	Total money.Amount
}

// Amt is an alias; literals through it still name money.Amount.
type Amt = money.Amount

var defaultAmount money.Amount // want `zero money.Amount declaration bypasses its constructor`

var _ money.Amount

var parsed, _ = ids.Parse("x")

func literals() {
	a := money.Amount{} // want `money.Amount composite literal bypasses its constructor; build it with a constructor from money or mark the site with //analysis:constructor-bypass <reason>`
	p := &money.Amount{} // want `money.Amount composite literal bypasses its constructor`
	list := []money.Amount{{}, {}} // want `money.Amount composite literal` `money.Amount composite literal`
	byName := map[string]money.Amount{"a": {}} // want `money.Amount composite literal`
	box := money.Box[int]{} // want `money.Box composite literal bypasses its constructor`
	alias := Amt{} // want `money.Amount composite literal`
	order := Order{Total: money.Amount{}} // want `money.Amount composite literal`
	_, _, _, _, _, _, _ = a, p, list, byName, box, alias, order
}

func conversions(raw string, order ids.OrderID, existing ids.ShipmentID) {
	_ = ids.ShipmentID(raw) // want `conversion to ids.ShipmentID bypasses its constructor`
	_ = ids.ShipmentID("x") // want `conversion to ids.ShipmentID bypasses its constructor`
	_ = money.Cents(5) // want `conversion to money.Cents bypasses its constructor`
	_ = ids.ShipmentID(order) // want `conversion to ids.ShipmentID bypasses its constructor`
	_ = sub.TrackingID(raw) // want `conversion to sub.TrackingID bypasses its constructor`
	_ = (ids.ShipmentID)(raw) // want `conversion to ids.ShipmentID bypasses its constructor`
	_ = ids.Kind(len(raw)) // want `conversion to ids.Kind bypasses its constructor`
	_ = ids.ShipmentID(existing)
	_ = string(existing)
	_ = money.Currency(nil)
	_ = (*money.Amount)(nil)
}

func zeros() {
	var a money.Amount // want `zero money.Amount declaration bypasses its constructor`
	var x, y ids.ShipmentID // want `zero ids.ShipmentID declaration` `zero ids.ShipmentID declaration`
	var b money.Box[string] // want `zero money.Box declaration`
	var pointer *money.Amount
	var initialized = mustAmount()
	var typed money.Amount = mustAmount()
	var currency money.Currency
	var free money.Free
	_ = new(money.Amount) // want `new\(money.Amount\) bypasses its constructor`
	_ = new(ids.ShipmentID) // want `new\(ids.ShipmentID\) bypasses its constructor`
	_ = new(money.Free)
	_ = new(a)
	_, _, _, _, _, _, _, _ = a, x, y, b, pointer, initialized, typed, currency
	_ = free
}

const raw = "r"

const local ids.Kind = 3 // want `constant converted to ids.Kind bypasses its constructor`

func lookup(ids.ShipmentID) {}

func constants(ch chan ids.ShipmentID, list []ids.ShipmentID) ids.ShipmentID {
	var id ids.ShipmentID = "x" // want `constant converted to ids.ShipmentID bypasses its constructor`
	id = "y" // want `constant converted to ids.ShipmentID`
	id = raw // want `constant converted to ids.ShipmentID`
	id = "a" + "b" // want `constant converted to ids.ShipmentID`
	var negative ids.Kind = -1 // want `constant converted to ids.Kind`
	_ = negative
	_ = Order{ID: "z"} // want `constant converted to ids.ShipmentID`
	_ = []ids.ShipmentID{"e"} // want `constant converted to ids.ShipmentID`
	_ = map[ids.ShipmentID]int{"k": 1} // want `constant converted to ids.ShipmentID`
	lookup("w") // want `constant converted to ids.ShipmentID`
	ch <- "u" // want `constant converted to ids.ShipmentID`
	list = append(list, "t") // want `constant converted to ids.ShipmentID`
	if id == "x" || id != ids.Unknown {
		return ("p") // want `constant converted to ids.ShipmentID`
	}
	switch id {
	case "c":
	}
	byID := map[ids.ShipmentID]int{}
	_ = byID["m"]
	known := ids.Unknown
	_, _ = known, list
	return "v" // want `constant converted to ids.ShipmentID`
}

func arithmetic(c money.Cents) money.Cents {
	c += 1
	return c * 2
}

func calls(a money.Amount, value any) (money.Amount, bool) {
	built, _ := money.New(5)
	_ = a.Add(built)
	asserted, ok := value.(money.Amount)
	_ = money.Zero
	_ = ids.Hide()
	return asserted, ok
}

func markers(raw string) {
	//analysis:constructor-bypass the legacy import writes unchecked IDs
	_ = ids.ShipmentID(raw)
	/* want `constructor-only: an //analysis:constructor-bypass marker needs a reason` */ //analysis:constructor-bypass
	_ = ids.ShipmentID(raw) // want `conversion to ids.ShipmentID`
	_ = ids.ShipmentID(raw) /* want `conversion to ids.ShipmentID` */ //analysis:constructor-bypass trailing comments exempt nothing
	//analysis:constructor-bypassing is another word
	_ = ids.ShipmentID(raw) // want `conversion to ids.ShipmentID`
}

func limits() {
	_ = zero[money.Amount]()
	_ = make([]money.Amount, 3)
	_ = named()
	var byID map[string]money.Amount
	_ = byID["missing"]
}

func zero[T any]() T {
	var t T
	return t
}

func named() (a money.Amount) { return }

var errFail = errors.New("fail")

func failed() (money.Amount, ids.ShipmentID, error) {
	return money.Amount{}, "", errFail // want `constant converted to ids.ShipmentID`
}

func flagged() (ids.Flag, error) {
	return false, errFail // want `constant converted to ids.Flag`
}

func missing() (ids.ShipmentID, ids.Kind, bool) {
	return "", 0, false // want `constant converted to ids.ShipmentID` `constant converted to ids.Kind`
}

func zeroVariable(fail bool) (money.Amount, error) {
	var zero money.Amount
	if fail {
		return (zero), errFail
	}
	return zero, errors.New("other")
}

func notFound(known bool) (ids.ShipmentID, bool) {
	var zero ids.ShipmentID
	if !known {
		return zero, false
	}
	return mustID(), true
}

func zeroVariableReturnedOnSuccess(fail bool) (money.Amount, error) {
	var zero money.Amount // want `zero money.Amount declaration`
	if fail {
		return zero, errFail
	}
	return zero, nil
}

func zeroVariableAssigned() (money.Amount, error) {
	var zero money.Amount // want `zero money.Amount declaration`
	zero = mustAmount()
	return zero, errFail
}

func zeroVariableUnused() {
	var zero money.Amount // want `zero money.Amount declaration`
	_ = zero
}

func mustID() ids.ShipmentID {
	id, _ := ids.Parse("x")
	return id
}

func discardedOnlyWhenZero() (ids.Route, ids.ShipmentID, error) {
	return ids.Route{From: "a"}, "x", errFail // want `ids.Route composite literal` `constant converted to ids.ShipmentID`
}

func succeeded() (money.Amount, ids.ShipmentID, error) {
	return money.Amount{}, "", nil // want `money.Amount composite literal` `constant converted to ids.ShipmentID`
}

func found() (ids.ShipmentID, bool) {
	return "", true // want `constant converted to ids.ShipmentID`
}

func lastIsZero() ids.Kind {
	return 0 // want `constant converted to ids.Kind`
}

func zeroAfterError() (error, ids.Kind) {
	return errFail, 0 // want `constant converted to ids.Kind`
}

func mustAmount() money.Amount {
	a, _ := money.New(1)
	return a
}
