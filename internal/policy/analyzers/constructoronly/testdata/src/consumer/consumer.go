package consumer

import (
	"context"
	"errors"
	"io"
	"ids"
	"ids/sub"
	"money" // want `constructor-only type money.Missing is not declared, so it governs nothing` `constructor-only type money.Legacy is an alias; list the type it aliases` `constructor-only type money.New is not a type` `constructor-only type money.Currency is an interface`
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
	_ = []*money.Amount{{}} // want `money.Amount composite literal`
	_ = map[string]*ids.Route{"a": {From: "b"}} // want `ids.Route composite literal`
	_ = []*money.Free{{}}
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
	_ = ids.ShipmentID(raw) /* want `conversion to ids.ShipmentID` `an //analysis:constructor-bypass marker needs a reason` */ //analysis:constructor-bypass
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
	return money.Amount{}, "", errors.New("fail") // want `constant converted to ids.ShipmentID`
}

func sentinel() (money.Amount, error) {
	return money.Amount{}, errFail
}

func importedSentinel() (money.Amount, error) {
	return money.Amount{}, io.EOF
}

func validate(string) error { return nil }

func guarded(raw string) (money.Amount, error) {
	if err := validate(raw); err != nil {
		return money.Amount{}, err
	}
	if err := validate(raw); nil != err {
		for range 1 {
			return money.Amount{}, (err)
		}
	}
	return mustAmount(), nil
}

func unguarded(raw string) (money.Amount, error) {
	err := validate(raw)
	if raw == "" {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	if err == nil {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	if err != nil {
	} else {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	if other := validate(raw); other != nil {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	if err != nil && raw == "" {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	if err.Error() != "" {
		return money.Amount{}, err // want `money.Amount composite literal`
	}
	return money.Amount{}, error(err) // want `money.Amount composite literal`
}

func flagged() (ids.Flag, error) {
	return false, errFail // want `constant converted to ids.Flag`
}

func missing() (ids.ShipmentID, ids.Kind, bool) {
	return "", 0, false // want `constant converted to ids.ShipmentID` `constant converted to ids.Kind`
}

func zeroVariable(raw string) (money.Amount, error) {
	var zero money.Amount
	if err := validate(raw); err != nil {
		return (zero), err
	}
	return zero, errors.New("other")
}

func zeroVariableWithSentinel() (money.Amount, error) {
	var zero money.Amount
	return zero, errFail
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
		return zero, errors.New("fail")
	}
	return zero, nil
}

func lookupAll(ids.IDs) {}

func nils(list ids.IDs) ids.IDs {
	_ = ids.IDs(nil) // want `conversion to ids.IDs bypasses its constructor`
	var empty ids.IDs = nil // want `constant converted to ids.IDs bypasses its constructor`
	empty = nil // want `constant converted to ids.IDs`
	lookupAll(nil) // want `constant converted to ids.IDs`
	if list == nil || empty != nil {
		return nil // want `constant converted to ids.IDs`
	}
	var pointer *money.Amount = nil
	_ = pointer
	byList := map[ids.Kind]ids.IDs{0: nil} // want `constant converted to ids.Kind` `constant converted to ids.IDs`
	keyed := map[*money.Amount]ids.IDs{nil: {}} // want `ids.IDs composite literal`
	lists := []ids.IDs{nil, 1: nil} // want `constant converted to ids.IDs` `constant converted to ids.IDs`
	holder := struct{ IDs ids.IDs }{nil} // want `constant converted to ids.IDs`
	named := holder
	named = struct{ IDs ids.IDs }{IDs: nil} // want `constant converted to ids.IDs`
	channel := make(chan ids.IDs, 1)
	channel <- nil // want `constant converted to ids.IDs`
	appendAll := func(more ...ids.IDs) ids.IDs {
		return nil // want `constant converted to ids.IDs`
	}
	_ = appendAll(nil, nil) // want `constant converted to ids.IDs` `constant converted to ids.IDs`
	_ = appendAll([]ids.IDs{}...)
	_, _, _, _ = byList, keyed, lists, named
	return list
}

func generic[T ~[]ids.IDs, C ~chan ids.IDs](channel C) T {
	channel <- nil
	return T{nil}
}

type failure struct{ err error }

func (f failure) fail() (money.Amount, error) {
	return money.Amount{}, f.err // want `money.Amount composite literal`
}

type rejection struct{ reason string }

func (r rejection) Error() string { return r.reason }

func rejected() (money.Amount, error) {
	return money.Amount{}, rejection{reason: "closed"}
}

func rejectedPointer() (money.Amount, error) {
	return money.Amount{}, &rejection{}
}

func dereferenced(stored *error) (money.Amount, error) {
	return money.Amount{}, *stored // want `money.Amount composite literal`
}

type holder struct{ IDs ids.IDs }

func conversionsOfNil() {
	_ = context.CancelFunc(nil)
	_ = (func())(nil)
	_ = []*holder{{IDs: nil}} // want `constant converted to ids.IDs`
	_ = []*holder{{nil}} // want `constant converted to ids.IDs`
}

func indexed(errs []error) (money.Amount, error) {
	return money.Amount{}, errs[0] // want `money.Amount composite literal`
}

func zeroVariableAssigned() (money.Amount, error) {
	var zero money.Amount
	zero = mustAmount()
	return zero, errors.New("fail")
}

func assignedBeforeRead(cents int64) (money.Amount, error) {
	var added money.Amount
	added, err := money.New(cents)
	if err != nil {
		return money.Amount{}, err
	}
	return added, nil
}

func assignedAfterUnrelatedStatements(cents int64) money.Amount {
	var (
		first money.Amount
		second money.Amount
	)
	cents++
	if cents > 10 {
		cents = 10
	}
	first = mustAmount()
	second, _ = money.New(cents)
	return first.Add(second)
}

func assignedInCase(kind int) money.Amount {
	switch kind {
	case 1:
		var picked money.Amount
	labeled:
		picked = mustAmount()
		if kind > 1 {
			goto labeled
		}
		return picked
	}
	return mustAmount()
}

func assignedOnlyInLoop(values []money.Amount) money.Amount {
	var effective money.Amount // want `zero money.Amount declaration`
	for _, value := range values {
		effective = value
	}
	return effective
}

func assignedOnlyInBranch(set bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if set {
		chosen = mustAmount()
	}
	return chosen
}

func readBeforeAssigned() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	keep(total)
	total = mustAmount()
	return total
}

func assignedFromItself() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	total = total.Add(mustAmount())
	return total
}

func capturedBeforeAssigned() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	read := func() money.Amount { return total }
	total = mustAmount()
	return read()
}

func addressTakenBeforeAssigned() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	pointer := &total
	total = mustAmount()
	return *pointer
}

func readByLaterSpec() money.Amount {
	var (
		total money.Amount // want `zero money.Amount declaration`
		copied = total
	)
	total = mustAmount()
	return copied
}

func skippedByGoto(skip bool) money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	if skip {
		goto done
	}
	total = mustAmount()
done:
	return total
}

func assignedIntoField() Order {
	var total money.Amount // want `zero money.Amount declaration`
	var order Order
	order.Total = total
	total = mustAmount()
	return order
}

func assignedInBothBranches(set bool) money.Amount {
	var chosen money.Amount
	if set {
		chosen = mustAmount()
	} else {
		chosen, _ = money.New(2)
	}
	return chosen
}

func assignedInElseIfChain(kind int) money.Amount {
	var chosen money.Amount
	if kind == 1 {
		chosen = mustAmount()
	} else if next := kind + 1; next == 3 {
		keep(mustAmount())
		chosen = mustAmount()
	} else {
		if kind > 5 {
			chosen = mustAmount()
		} else {
			chosen, _ = money.New(int64(kind))
		}
	}
	return chosen
}

func assignedInEveryCase(kind int) money.Amount {
	var chosen money.Amount
	switch kind {
	case 1, 2:
		chosen = mustAmount()
	default:
		chosen, _ = money.New(int64(kind))
	}
	return chosen
}

func assignedInEveryTypeCase(value any) money.Amount {
	var chosen money.Amount
	switch typed := value.(type) {
	case int64:
		chosen, _ = money.New(typed)
	default:
		chosen = mustAmount()
	}
	return chosen
}

func assignedWithoutFinalElse(kind int) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if kind == 1 {
		chosen = mustAmount()
	} else if kind == 2 {
		chosen = mustAmount()
	}
	return chosen
}

func assignedWithoutDefault(kind int) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch kind {
	case 1:
		chosen = mustAmount()
	case 2:
		chosen, _ = money.New(2)
	}
	return chosen
}

func assignedWithoutTypeDefault(value any) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch value.(type) {
	case int64:
		chosen = mustAmount()
	}
	return chosen
}

func readInOneBranch(set bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if set {
		keep(chosen)
		chosen = mustAmount()
	} else {
		chosen = mustAmount()
	}
	return chosen
}

func readInOneCase(kind int) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch kind {
	case 1:
		chosen = chosen.Add(mustAmount())
	default:
		chosen = mustAmount()
	}
	return chosen
}

func readInCondition(set bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if set && chosen.Add(mustAmount()) == mustAmount() {
		chosen = mustAmount()
	} else {
		chosen = mustAmount()
	}
	return chosen
}

func readInCaseExpression(other money.Amount) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch other {
	case chosen:
		chosen = mustAmount()
	default:
		chosen = mustAmount()
	}
	return chosen
}

func brokenOutOfCase(kind int, skip bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch kind {
	case 1:
		if skip {
			break
		}
		chosen = mustAmount()
	default:
		chosen = mustAmount()
	}
	return chosen
}

func gotoInBranch(set bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if set {
		goto done
	} else {
		chosen = mustAmount()
	}
	chosen = mustAmount()
done:
	return chosen
}

func gotoAfterAssignmentInBranch(set bool) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	if set {
		chosen = mustAmount()
		goto done
	} else {
		chosen = mustAmount()
	}
done:
	return chosen
}

func gotoAfterAssignmentInCase(kind int) money.Amount {
	var chosen money.Amount // want `zero money.Amount declaration`
	switch kind {
	case 1:
		chosen = mustAmount()
		goto done
	default:
		chosen = mustAmount()
	}
done:
	return chosen
}

func swapped(other money.Amount) (money.Amount, money.Amount) {
	var first money.Amount // want `zero money.Amount declaration`
	second := mustAmount()
	first, second = second, first
	return first, second
}

func shadowedInBlock() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	{
		total := mustAmount()
		keep(total)
	}
	return total
}

func assignedFromSibling() money.Amount {
	var first, second money.Amount // want `zero money.Amount declaration`
	first = second
	return first
}

func keep(money.Amount) {}

func lookupOptional(value *string) (money.Amount, bool, error) {
	if value == nil || *value == "" {
		return money.Amount{}, false, nil
	}
	amount, err := money.New(int64(len(*value)))
	if err != nil {
		return money.Amount{}, false, err
	}
	return amount, true, nil
}

func lookupFlagFirst(known bool) (bool, money.Amount) {
	if !known {
		return false, money.Amount{}
	}
	return true, mustAmount()
}

func lookupVariable(known bool) (money.Amount, bool, error) {
	var zero money.Amount
	if !known {
		return zero, false, nil
	}
	return mustAmount(), true, nil
}

func lookupFound() (money.Amount, bool, error) {
	return money.Amount{}, true, nil // want `money.Amount composite literal`
}

func lookupConflicting() (money.Amount, bool, bool) {
	return money.Amount{}, false, true // want `money.Amount composite literal`
}

func lookupTypedFalse(known bool) (money.Amount, Missing, error) {
	return money.Amount{}, Missing(known), nil // want `money.Amount composite literal`
}

// Missing is a named bool whose value is not a constant here.
type Missing bool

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

func readByMethodCall() money.Amount {
	var total money.Amount // want `zero money.Amount declaration`
	total.Add(mustAmount())
	return total
}

var assignedLater money.Amount // want `zero money.Amount declaration`

func assignPackageLevel() {
	assignedLater = mustAmount()
}
