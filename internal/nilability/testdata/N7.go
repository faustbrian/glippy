// N7: slices are never tracked as nil, since a nil slice cannot cause a nil
// panic: indexing it is a bounds failure, and len, range and append accept
// it. NilAway makes slices nilable by default.
package p

func silentNilSlice() int {
	var values []int
	total := len(values)
	for _, value := range values {
		total += value
	}
	return total + len(append(values, 1))
}
