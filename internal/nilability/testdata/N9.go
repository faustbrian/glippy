// N9: loads from address-taken locals are Unknown in phase 1, so an
// out-parameter target is never reported and needs no model.
package p

type T struct{ f int }

func fill(target **T) { *target = &T{} }

func silentOutParameter() int {
	var value *T
	fill(&value)
	return value.f
}
