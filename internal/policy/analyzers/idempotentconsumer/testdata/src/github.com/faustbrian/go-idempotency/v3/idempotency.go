package idempotency

import "context"

type Processor struct{}

func (*Processor) Handle(ctx context.Context, key string, run func(context.Context) error) error {
	return run(ctx)
}

const HeaderName = "Idempotency-Key"

func Key() string { return "" }

type Store struct{}

func (Store) Get() string { return "" }
