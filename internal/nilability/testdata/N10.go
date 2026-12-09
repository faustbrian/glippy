// N10: in a concrete-type switch arm the bound variable is Unknown, since the
// interface may hold a typed nil. NilAway moves the arm's assertions to the
// operand and reports when the operand may be nil, as value may here.
package p

var c bool

type T struct{ f int }

type I interface{ M() }

func (*T) M() {}

func silentConcreteArm() int {
	var value any
	if c {
		value = &T{}
	}
	switch typed := value.(type) {
	case *T:
		return typed.f
	case I:
		typed.M()
	}
	return 0
}
