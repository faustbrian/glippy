// N11: field reads are Unknown until phase 2, so a field set to nil and read
// back in the same function is not reported. NilAway tracks field selector
// paths within one function.
package p

type T struct {
	f int
	next *T
}

func silentFieldRead(value *T) int {
	if value == nil {
		return 0
	}
	value.next = nil
	return value.next.f
}
