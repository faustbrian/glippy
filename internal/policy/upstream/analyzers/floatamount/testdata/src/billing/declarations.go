package billing

type float = float64

type Invoice struct {
	Amount       float64    // want `money/no-float-amount: field Amount has floating-point type float64; use a go-money value`
	UnitPrice    float32    // want `money/no-float-amount: field UnitPrice has floating-point type float32`
	TotalPrice   *float64   // want `money/no-float-amount: field TotalPrice has floating-point type \*float64`
	Fees         []float64  // want `money/no-float-amount: field Fees has floating-point type \[\]float64`
	ShippingCost [2]float64 // want `money/no-float-amount: field ShippingCost has floating-point type \[2\]float64`
	PriceCents   float64    // want `money/no-float-amount: field PriceCents has floating-point type float64`
	tax_total    float64    // want `money/no-float-amount: field tax_total has floating-point type float64`
	Balance      float      // want `money/no-float-amount: field Balance has floating-point type float`
	Refund       Euros      // want `money/no-float-amount: field Refund has floating-point type Euros`
	VATRefunds   []Euros    // want `money/no-float-amount: field VATRefunds has floating-point type \[\]Euros`
	Line         struct {
		NetAmount float64 // want `money/no-float-amount: field NetAmount has floating-point type float64`
	}
}

func Charge(price float64, quantity int) (subtotal float64) { // want `money/no-float-amount: parameter price has floating-point type float64` `money/no-float-amount: result subtotal has floating-point type float64`
	return price * float64(quantity)
}

type Gateway interface {
	Capture(payment float64) error // want `money/no-float-amount: parameter payment has floating-point type float64`
}

type Ledger[T ~float32 | ~float64] struct {
	Payout T // want `money/no-float-amount: field Payout has floating-point type T`
}

type Exact[T float64] struct {
	Cost T // want `money/no-float-amount: field Cost has floating-point type T`
}

type floatSet interface{ ~float32 | ~float64 }

type Nested[T interface {
	floatSet
	String() string
}] struct {
	Charges []T // want `money/no-float-amount: field Charges has floating-point type \[\]T`
}

// Later fields and names in one declaration are still checked after an
// accepted one.
type Order struct {
	ID            string
	Weight, Price float64 // want `money/no-float-amount: field Price has floating-point type float64`
	Total         float64 // want `money/no-float-amount: field Total has floating-point type float64`
}
