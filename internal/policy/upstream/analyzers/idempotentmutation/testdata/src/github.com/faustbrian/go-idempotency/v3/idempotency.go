package idempotency

type Key struct{ value string }

func NewKey(namespace, tenant, operation, caller, value string) (Key, error) {
	return Key{value: value}, nil
}

type BeginRequest struct{ Key Key }

type BeginResult struct{}

type Store interface{}

type Service struct{}

func (*Service) Begin(BeginRequest) (BeginResult, error) { return BeginResult{}, nil }

func (*Service) Inspect(Key) (BeginResult, error) { return BeginResult{}, nil }

type Error struct{ Reason string }

func (*Error) Error() string { return "" }
