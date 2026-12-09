// N9: an address-taken local is tracked within one function. A load reads
// its zero value, the nearest dominating store to it or load of it, or what
// a modeled call that fills it as an out-parameter leaves there, unless
// something that could change it runs between; once its address escapes,
// a call can. json.Unmarshal is not modeled, since decoding null stores a
// nil pointer, so its target is Unknown after the call.
package p

type T struct{ f int }

func fill(target **T) { *target = &T{} }

func silentOutParameter() int {
	var value *T
	fill(&value)
	return value.f
}

func reportedZeroValue() int {
	var value *T
	pointer := &value
	if pointer == nil {
		return 0
	}
	return value.f
}

func reportedStoredNil() int {
	var value *T
	pointer := &value
	*pointer = nil
	return value.f
}

func silentStoredValue() int {
	var value *T
	pointer := &value
	*pointer = &T{}
	return value.f
}
