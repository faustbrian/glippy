// N7: slices are never tracked as nil, since a nil slice cannot cause a nil
// panic: indexing it is a bounds failure, and len, range and append accept
// it. NilAway makes slices nilable by default.
package p

var c bool

func silentNilSlice() int {
	var values []int
	if c {
		values = []int{1}
	}
	total := len(values) + values[0]
	for _, value := range values[1:] {
		total += value
	}
	return total + len(append(values, 1))
}
