// N5: a map read keyed by ranging over the same map cannot miss when nothing
// writes the map, so it is not reported. NilAway reports it.
package p

type T struct{ f int }

func silentRangeKey(m map[string]*T) int {
	total := 0
	for key := range m {
		total += m[key].f
	}
	return total
}

func reportedRangeKeyAfterDelete(m map[string]*T) int {
	total := 0
	for key := range m {
		delete(m, key)
		total += m[key].f
	}
	return total
}
