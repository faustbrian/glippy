package money

// Amount is a governed value type.
type Amount struct{ cents int64 }

// Cents is a governed numeric type.
type Cents int64

// Zero is a typed constant of a governed type.
const Zero Cents = 0

// Currency is an interface; interfaces carry no constructor invariant.
type Currency interface{ Code() string }

// Box is a governed generic type.
type Box[T any] struct{ value T }

// Free is not governed.
type Free struct{ note string }

// New is the constructor.
func New(cents int64) (Amount, error) { return Amount{cents: cents}, nil }

// Add derives a value through a method.
func (a Amount) Add(b Amount) Amount { return Amount{cents: a.cents + b.cents} }

func own() (Amount, Cents, *Amount) {
	var zero Amount
	_ = zero
	return Amount{}, Cents(1), new(Amount)
}

// Legacy is an alias, which a type list cannot govern.
type Legacy = Free
