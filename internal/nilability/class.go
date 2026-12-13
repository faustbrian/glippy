// Package nilability holds glippy's nil-safety analysis: which values may be
// nil and where a nil value would panic.
package nilability

// Class names the operation at which a nil value panics. Every nil-safety rule
// reports exactly one class per finding, at the position of that operation,
// and the NilAway parity scoreboard matches findings to NilAway's
// expectations by class and line.
type Class string

const (
	// Dereference is a dereference of a nil pointer other than a field access
	// or a method call, including indexing, slicing or ranging over a nil
	// pointer to an array.
	Dereference Class = "nil-dereference"
	// FieldAccess is a field read or write through a nil pointer.
	FieldAccess Class = "nil-field-access"
	// MethodCall is a method call on a nil receiver that panics: a method
	// called through a nil interface value, or a value-receiver method or a
	// method promoted from an embedded field called through a nil pointer.
	MethodCall Class = "nil-method-call"
	// SliceIndex is an index into a nil slice. Indexing, slicing or ranging
	// over a nil pointer to an array is a Dereference.
	SliceIndex Class = "nil-slice-index"
	// MapWrite is a write into a nil map.
	MapWrite Class = "nil-map-write"
	// AnnotationContract is a nil value reaching a parameter, result or
	// variable that a NilAway annotation comment declares non-nil.
	AnnotationContract Class = "nil-annotation-contract"
)

// Classes returns every class, in the order the constants are declared.
func Classes() []Class {
	return []Class{
		Dereference,
		FieldAccess,
		MethodCall,
		SliceIndex,
		MapWrite,
		AnnotationContract,
	}
}
