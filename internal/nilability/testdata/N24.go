// N24: a map read keyed by a recomputed index, or through a field, is a
// fresh read, as is a read through a field or a global map, so a nil check
// of an earlier read does not cover it.
package p

type T struct{ f int }

type holder struct{ m map[string]*T }

var global map[string]*T

func reportedRecomputedKey(m map[int]*T, s []int) int {
	if m[len(s)-1] == nil {
		return 0
	}
	return m[len(s)-1].f
}

func reportedFieldMap(h *holder) int {
	if h.m["k"] == nil {
		return 0
	}
	return h.m["k"].f
}

func reportedGlobalMap() int {
	if global["k"] == nil {
		return 0
	}
	return global["k"].f
}
