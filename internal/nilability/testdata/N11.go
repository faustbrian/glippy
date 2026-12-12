// N11: a struct field is tracked within one function. A load of a field
// reads what the nearest dominating store or load of that field on the
// same object gave, unless something that could change the field runs
// between. A field nothing set since its struct was allocated in the
// function reads its nil zero value. A call counts as such a write unless the object is a local
// allocation whose address never escapes. NilAway assumes calls never
// change fields.
package p

import "unsafe"

type T struct {
	f int
	next *T
	err error
}

func reportedStoredNil(value *T) int {
	if value == nil {
		return 0
	}
	value.next = nil
	return value.next.f
}

func reportedLocal() int {
	local := &T{}
	local.next = nil
	noop()
	return local.next.f
}

func silentCallBetween(value *T, change func(*T)) int {
	if value == nil {
		return 0
	}
	value.next = nil
	change(value)
	return value.next.f
}

func silentOtherObject(left, right *T) int {
	if left == nil || right == nil {
		return 0
	}
	left.next = nil
	right.next = &T{}
	return right.next.f
}

func silentDistinctLocals() int {
	left, right := &T{}, &T{}
	left.next = nil
	right.next = &T{}
	return right.next.f
}

// left may be right, so the store to left.next may have changed right.next,
// which is then Unknown rather than the earlier non-nil value.
func silentMaybeSameObject(left, right *T) int {
	if left == nil || right == nil {
		return 0
	}
	right.next = &T{}
	left.next = nil
	return right.next.f
}

func noop() {}

func reportedDistinctLocals() int {
	left, right := &T{}, &T{}
	right.next = nil
	left.next = &T{}
	return right.next.f
}

type U struct {
	next *T
}

type V U

func silentWholeStructCopy(value, other *T) int {
	if value == nil || other == nil {
		return 0
	}
	value.next = nil
	*value = *other
	return value.next.f
}

type Box struct {
	t *T
}

func change(t *T) {
	t.next = &T{}
}

func silentEscapesThroughContainer() int {
	inner := &T{}
	box := &Box{}
	box.t = inner
	inner.next = nil
	change(box.t)
	return inner.next.f
}

func silentConvertedStruct(u *U) int {
	if u == nil {
		return 0
	}
	u.next = nil
	(*V)(u).next = &T{}
	return u.next.f
}

func silentEscapesThroughContainerCopy() int {
	inner := &T{}
	box := &Box{}
	box.t = inner
	inner.next = nil
	copied := *box
	change(copied.t)
	return inner.next.f
}

func reportedZeroField() int {
	fresh := &T{}
	return fresh.next.f
}

func reportedZeroValueStruct() int {
	var value T
	return value.next.f
}

func silentSetField() int {
	fresh := &T{}
	fresh.next = &T{}
	return fresh.next.f
}

func silentZeroFieldChangedByCall() int {
	fresh := &T{}
	change(fresh)
	return fresh.next.f
}

func reportedZeroLiteralStruct() int {
	var value = T{}
	return value.next.f
}

func silentWholeLiteralStruct() int {
	var value = T{next: &T{}}
	return value.next.f
}

func silentBranchStore(c bool) int {
	var value T
	if c {
		value.next = &T{}
	} else {
		value.next = &T{}
	}
	return value.next.f
}

func silentClosureStore() int {
	var value T
	func() {
		value.next = &T{}
	}()
	return value.next.f
}

func silentLoopBackEdgeStore(n int) int {
	var value T
	total := 0
	for i := range n {
		if i > 0 {
			total += value.next.f
		}
		value.next = &T{}
	}
	return total
}

type punned struct {
	n int
	p unsafe.Pointer
}

func silentUnsafeStore() int {
	fresh := &T{}
	raw := (*punned)(unsafe.Pointer(fresh))
	raw.p = unsafe.Pointer(&T{})
	return fresh.next.f
}

// The second read of fresh.next may see the store through the punned
// type, so it does not reuse the first read's nil (DEVELOP-7142).
func silentUnsafeStoreAfterRead() int {
	fresh := &T{}
	if fresh.next != nil {
		return 0
	}
	raw := (*punned)(unsafe.Pointer(fresh))
	raw.p = unsafe.Pointer(&T{})
	return fresh.next.f
}

// The same for a parameter's field, which no zero value covers.
func silentUnsafeParamStoreAfterRead(x *T) int {
	if x.next != nil {
		return 0
	}
	raw := (*punned)(unsafe.Pointer(x))
	raw.p = unsafe.Pointer(&T{})
	return x.next.f
}

type punnedNext struct {
	n int
	next *T
}

// Read through the punned type and store through the original one.
func silentOriginalStoreAfterPunnedRead(x *T) int {
	raw := (*punnedNext)(unsafe.Pointer(x))
	if raw.next != nil {
		return 0
	}
	x.next = &T{}
	return raw.next.f
}

// A store into a fresh allocation of another type cannot write x, so the
// checked nil is still forwarded.
func reportedUnsafeFreshStoreKeepsNil(x *T) int {
	if x.next != nil {
		return 0
	}
	tmp := &punnedNext{}
	tmp.n = 1
	_ = unsafe.Pointer(&tmp.n)
	return x.next.f
}

// p may be x, so the store through it may replace x's nil next
// (DEVELOP-7108).
func silentGenericAliasStore[P interface {
	*T
}](x, p P) int {
	(*x).next = nil
	(*p).next = &T{}
	return (*x).next.f
}

func reportedLoopCarriedStore(values []*T) int {
	var holder struct {
		last *T
	}
	holder.last = &T{}
	seen := false
	total := 0
	for _, value := range values {
		if seen {
			total += holder.last.f
			noop()
			holder.last = nil
		} else {
			holder.last = value
			seen = true
		}
	}
	return total
}

func silentLoopCarriedNonNil(values []*T) int {
	var holder struct {
		last *T
	}
	holder.last = &T{}
	total := 0
	for range values {
		total += holder.last.f
		noop()
		holder.last = &T{}
	}
	return total
}

type holderT struct {
	last *T
}

func silentLoopCarriedEscaped(values []*T, refill func(*holderT)) int {
	var holder holderT
	holder.last = &T{}
	total := 0
	for range values {
		total += holder.last.f
		holder.last = nil
		refill(&holder)
	}
	return total
}

func silentLazyInitializedField(values []*T) int {
	var holder holderT
	holder.last = nil
	if len(values) > 0 {
		holder.last = values[0]
	}
	if holder.last == nil {
		holder.last = &T{}
	}
	noop()
	return holder.last.f
}

func silentLoopCarriedChecked(keys []int, cache map[int]*T) int {
	var holder holderT
	holder.last = &T{}
	total := 0
	for _, key := range keys {
		total += holder.last.f
		if value := cache[key]; value != nil {
			holder.last = value
		}
	}
	return total
}

func silentLoopCarriedSkipped(values []*T) int {
	var holder holderT
	holder.last = &T{}
	total := 0
	for _, value := range values {
		if value == nil {
			total += holder.last.f
			continue
		}
		holder.last = value
	}
	return total
}

func reportedLoopCarriedFromLoad(cache map[int]*T, values []*T) int {
	var holder holderT
	holder.last = cache[0]
	println(holder.last)
	total := 0
	for range values {
		total += holder.last.f
		holder.last = &T{}
	}
	return total
}

func reportedLoopCarriedExplicitNil(values []*T) int {
	var holder holderT
	holder.last = nil
	total := 0
	for index := range values {
		if index > 0 {
			total += holder.last.f
		}
		holder.last = &T{}
	}
	return total
}
