// N24: a map read keyed by the same pure expression of the same values, or
// through the same field or global map, repeats an earlier read when
// nothing between could change the key, the field, the global or the map.
// A key loaded through an element or an address-taken local, a call
// between, or a write that could change a loaded key or map leaves it a
// fresh read.
package p

type T struct{ f int }

type holder struct{ m map[string]*T }

type keyed struct{ k int }

var global map[string]*T

var globalKey int

func change() {}

func silentLengthKey(m map[int]*T, s []int) int {
	if m[len(s)-1] == nil {
		return 0
	}
	return m[len(s)-1].f
}

func silentFieldKey(m map[int]*T, k *keyed) int {
	if m[k.k] == nil {
		return 0
	}
	return m[k.k].f
}

func silentConvertedKey(m map[string]*T, b byte) int {
	if m[string(b)] == nil {
		return 0
	}
	return m[string(b)].f
}

func silentBytesKey(m map[string]*T, b []byte) int {
	if m[string(b)] == nil {
		return 0
	}
	return m[string(b)].f
}

func silentGlobalKey(m map[int]*T) int {
	if m[globalKey+1] == nil {
		return 0
	}
	return m[globalKey+1].f
}

func silentFieldMap(h *holder) int {
	if h.m["k"] == nil {
		return 0
	}
	return h.m["k"].f
}

func silentGlobalMap() int {
	if global["k"] == nil {
		return 0
	}
	return global["k"].f
}

func silentFieldMapLazy(h *holder) int {
	if h.m["k"] == nil {
		h.m["k"] = &T{}
	}
	return h.m["k"].f
}

func reportedAppendedBetween(m map[int]*T, s []int) int {
	if m[len(s)-1] == nil {
		return 0
	}
	s = append(s, 0)
	return m[len(s)-1].f
}

func reportedKeyFieldWritten(m map[int]*T, k *keyed) int {
	if m[k.k] == nil {
		return 0
	}
	k.k++
	return m[k.k].f
}

func reportedOtherObjectKey(m map[int]*T, k, other *keyed) int {
	if m[k.k] == nil {
		return 0
	}
	return m[other.k].f
}

func reportedBytesWritten(m map[string]*T, b []byte) int {
	if m[string(b)] == nil {
		return 0
	}
	b[0] = 'x'
	return m[string(b)].f
}

func reportedCallKey(m map[int]*T, next func() int) int {
	if m[next()] == nil {
		return 0
	}
	return m[next()].f
}

func reportedGlobalKeyReassigned(m map[int]*T) int {
	if m[globalKey] == nil {
		return 0
	}
	globalKey = 2
	return m[globalKey].f
}

func reportedMapFieldWritten(h *holder, other map[string]*T) int {
	if h.m["k"] == nil {
		return 0
	}
	h.m = other
	return h.m["k"].f
}

func reportedCallBetweenFieldMap(h *holder) int {
	if h.m["k"] == nil {
		return 0
	}
	change()
	return h.m["k"].f
}

func reportedGlobalMapReassigned(other map[string]*T) int {
	if global["k"] == nil {
		return 0
	}
	global = other
	return global["k"].f
}

func reportedLengthOfMapWritten(m map[int]*T, keys map[string]int) int {
	if m[len(keys)] == nil {
		return 0
	}
	keys["new"] = 1
	return m[len(keys)].f
}

type inner struct{ k int }

type outer struct{ inner }

type node struct {
	m    map[string]*T
	next *node
}

func silentNestedFieldKey(m map[int]*T, x *outer) int {
	if m[x.inner.k] == nil {
		return 0
	}
	return m[x.k].f
}

func reportedNestedFieldWritten(m map[int]*T, x *outer) int {
	if m[x.inner.k] == nil {
		return 0
	}
	x.inner.k = 2
	return m[x.k].f
}

func reportedLocalKeyFieldWritten(m map[int]*T) int {
	k := &keyed{}
	if m[k.k] == nil {
		return 0
	}
	k.k = 1
	return m[k.k].f
}

func reportedArrayBackedBytesWritten(m map[string]*T) int {
	var array [2]byte
	b := array[:]
	if m[string(b)] == nil {
		return 0
	}
	array[0] = 'x'
	return m[string(b)].f
}

func reportedGlobalKeyLoadedBeforeStore(m map[int]*T) int {
	k := globalKey
	globalKey = 2
	if m[k] == nil {
		return 0
	}
	return m[globalKey].f
}

func reportedLazyLengthKeyChanged(m map[int]*T, keys map[string]int) int {
	if m[len(keys)] == nil {
		keys["x"] = 1
		m[len(keys)] = &T{}
	}
	return m[len(keys)].f
}

func silentAllocatedAfterRead(h *node) int {
	if h.m["k"] == nil {
		return 0
	}
	n := &node{m: map[string]*T{}}
	return h.m["k"].f + len(n.m)
}

func reportedAllocatedBeforeRead(h *node, swap bool) int {
	n := &node{m: map[string]*T{}}
	if swap {
		h = n
	}
	if h.m["k"] == nil {
		return 0
	}
	n.m = nil
	return h.m["k"].f
}

func reportedGenericLength[C chan int | []int](m map[int]*T, c C) int {
	if m[len(c)] == nil {
		return 0
	}
	return m[len(c)].f
}

// SSA converts a type parameter with several core types by a
// multiconvert, which is never an equal key.
func reportedGenericMultiConversion[B ~[]byte | ~string](m map[string]*T) int {
	var array [2]byte
	b := B(array[:])
	if m[string(b)] == nil {
		return 0
	}
	array[0] = 'x'
	return m[string(b)].f
}

func reportedGenericConversion[B ~[]byte](m map[string]*T) int {
	var array [2]byte
	b := B(array[:])
	if m[string(b)] == nil {
		return 0
	}
	array[0] = 'x'
	return m[string(b)].f
}
