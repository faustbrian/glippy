package decimal

type Decimal struct{ text string }

func New(value int64) Decimal { return Decimal{} }

func Parse(input string) (Decimal, error) { return Decimal{text: input}, nil }
