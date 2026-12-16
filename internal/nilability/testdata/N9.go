// N9: an address-taken local is tracked within one function. A load reads
// its zero value, the nearest dominating store to it or load of it, or what
// a modeled call that fills it as an out-parameter leaves there, unless
// something that could change it runs between; once its address escapes,
// a call, a defer or a deferred-call run can. Here as, decode and load are
// modeled as filling their first parameter when they return true or a nil
// error. json.Unmarshal is modeled with may-leave-nil instead, since
// decoding null stores a nil pointer with a nil error (N57).
package p

type T struct{ f int }

func fill(target **T) { *target = &T{} }

func as(target **T) bool { return false }

func decode(target **T) error { return nil }

func load(target **T) (int, error) { return 0, nil }

func observe(func()) {}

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

func reportedCapturedStoredNil() int {
	var value *T
	observe(func() { _ = value })
	value = nil
	return value.f
}

func silentCapturedStoredValue() int {
	var value *T
	observe(func() { _ = value })
	value = &T{}
	return value.f
}

func silentCapturedValueChangedByCall() int {
	var value *T
	set := func() { value = &T{} }
	value = nil
	set()
	return value.f
}

func reportedCapturedNilInLoop(items []int) int {
	total := 0
	for range items {
		var value *T
		read := func() { _ = value }
		_ = read
		total += value.f
	}
	return total
}

func silentAsChecked(other *T) int {
	var value *T
	if as(&value) {
		return value.f
	}
	return other.f
}

func reportedAsDiscarded() int {
	var value *T
	as(&value)
	return value.f
}

func reportedAsFailed() int {
	var value *T
	if !as(&value) {
		return value.f
	}
	return 0
}

func silentDecodeChecked() int {
	var value *T
	if err := decode(&value); err != nil {
		return 0
	}
	return value.f
}

func reportedDecodeUnchecked() int {
	var value *T
	err := decode(&value)
	_ = value.f
	return len(err.Error())
}

func silentLoadChecked() int {
	var value *T
	if _, err := load(&value); err != nil {
		return 0
	}
	return value.f
}

func asAny(target any) bool { return false }

func silentAsThroughInterface(other *T) int {
	var value *T
	if asAny(&value) {
		return value.f
	}
	return other.f
}

func reportedAsThroughInterfaceDiscarded() int {
	var value *T
	asAny(&value)
	return value.f
}

func silentCommaOkThroughCapturedOk(m map[string]*T) int {
	var value *T
	var ok bool
	defer func() { _, _ = value, ok }()
	value, ok = m["k"]
	if !ok {
		return 0
	}
	return value.f
}

func silentAssertionThroughCapturedOk(x any) int {
	var value *T
	var ok bool
	defer func() { _, _ = value, ok }()
	value, ok = x.(*T)
	if !ok {
		return 0
	}
	return value.f
}
