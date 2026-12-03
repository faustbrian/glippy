package integer

type Integer struct{ value int64 }

func New(value int64) Integer { return Integer{value: value} }
