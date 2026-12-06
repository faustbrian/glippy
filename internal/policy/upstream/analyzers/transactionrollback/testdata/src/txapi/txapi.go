package txapi

type Tx struct{}

func (*Tx) Rollback() error { return nil }
func (*Tx) Commit() error   { return nil }

func Begin() (*Tx, error) { return &Tx{}, nil }

func BeginFor[T any]() (*Tx, error) { return &Tx{}, nil }

func BeginPair[A, B any]() (*Tx, error) { return &Tx{}, nil }

func BadResult() (*Tx, error) { return &Tx{}, nil }

type DB struct{}

func (DB) Begin() (*Tx, error) { return &Tx{}, nil }

// CtxTx has the pgx shape: Rollback and Commit take a context.
type CtxTx struct{}

func (*CtxTx) Rollback(ctx any) error { return nil }
func (*CtxTx) Commit(ctx any) error   { return nil }

func BeginCtx(ctx any) (*CtxTx, error) { return &CtxTx{}, nil }

// Counter is a transaction handle of integer kind, so it can be incremented.
type Counter int

func (Counter) Rollback() error { return nil }

func BeginCounter() (Counter, error) { return 0, nil }
