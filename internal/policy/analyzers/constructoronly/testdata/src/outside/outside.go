package outside

// Local types of an unrelated package are never governed.
type Local struct{ value int }

type Name string

func build() (Local, Name) {
	var zero Local
	_ = zero
	return Local{}, Name("x")
}
